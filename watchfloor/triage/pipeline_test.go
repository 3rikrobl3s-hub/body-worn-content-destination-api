package triage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

type blockingReasoner struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingReasoner) Assess(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	select {
	case <-b.release:
		return Assessment{Severity: rank.Info, Confidence: 0.95, Reason: "A vehicle is in the stall."}, nil
	case <-ctx.Done():
		return Assessment{}, ctx.Err()
	}
}

func harborFixture(t *testing.T, reasoner Reasoner) (*Store, *Agent, string) {
	t.Helper()
	st := NewStore()
	sched := uplink.New()
	tenant, err := st.CreateTenant("Harbor Logistics")
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSite(NewSite{
		TenantID:     tenant.ID,
		Name:         "Dock 4",
		Timezone:     "America/Chicago",
		Kind:         "warehouse",
		Medium:       string(uplink.Cellular),
		CapacityKbps: 20000,
	})
	if err != nil {
		t.Fatal(err)
	}
	sched.Register(site.Uplink)
	if err := st.SetPattern(site.ID, situation.Pattern{Windows: []situation.Window{{
		StartMin: 6 * 60,
		EndMin:   18 * 60,
		Classes:  []string{"human", "vehicle"},
		Label:    "loading shift",
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCamera(NewCamera{
		SiteID:   site.ID,
		Name:     "Yard North",
		Serial:   "YARD-1",
		ClipMode: ClipSim,
	}); err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(st, sched, reasoner)
	return st, agent, tenant.ID
}

func overnightHuman() oa.Primitive {
	return oa.Primitive{
		Serial:       "YARD-1",
		OccurredAt:   time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC),
		Scenario:     "perimeter",
		ScenarioType: "objectInArea",
		ObjectClass:  "human",
		Active:       true,
	}
}

func TestIngestIsVisibleWhileTheRankerIsBlocked(t *testing.T) {
	block := &blockingReasoner{started: make(chan struct{}), release: make(chan struct{})}
	st, agent, tenantID := harborFixture(t, block)
	ingested := make(chan Alert, 1)
	go func() {
		alert, err := agent.Ingest(context.Background(), tenantID, overnightHuman())
		if err != nil {
			t.Errorf("ingest: %v", err)
		}
		ingested <- alert
	}()
	select {
	case <-block.started:
	case <-time.After(2 * time.Second):
		t.Fatal("ranker did not start")
	}
	select {
	case alert := <-ingested:
		if alert.Status != StatusUnranked || alert.Severity != string(rank.Unranked) {
			t.Fatalf("published %+v", alert)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ingest blocked until ranking finished")
	}
	active := st.ActiveAlerts([]string{tenantID})
	if len(active) != 1 || active[0].Status != StatusUnranked {
		t.Fatalf("queue while ranking: %+v", active)
	}
	close(block.release)
	deadline := time.After(2 * time.Second)
	for {
		got := st.ActiveAlerts([]string{tenantID})
		if len(got) == 1 && got[0].Status == StatusRanked {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("rank did not land: %+v", got)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestRankWritesTheObservationAndDoesNotDropIt(t *testing.T) {
	var saw situation.Context
	reasoner := FuncReasoner(func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
		saw = sit
		if len(frame) == 0 {
			t.Fatal("vision ranker received no clip")
		}
		return Assessment{Severity: rank.High, Confidence: 0.91, Reason: "A person is against the north yard fence."}, nil
	})
	st, agent, tenantID := harborFixture(t, reasoner)
	alert, err := agent.IngestSync(context.Background(), tenantID, overnightHuman())
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRanked || alert.Severity != string(rank.High) {
		t.Fatalf("%+v", alert)
	}
	if alert.Reason != "A person is against the north yard fence." {
		t.Fatalf("reason %q", alert.Reason)
	}
	if saw.CameraName != "Yard North" || saw.ClassExpected {
		t.Fatalf("context %+v", saw)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 1 {
		t.Fatal("ranked alert left the active queue")
	}
}

func TestLowConfidenceEscalatesInsideThePipeline(t *testing.T) {
	reasoner := FuncReasoner(func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
		return Assessment{Severity: rank.Low, Confidence: 0.22, Reason: "An unclassified shape is in the yard."}, nil
	})
	st, agent, tenantID := harborFixture(t, reasoner)
	alert, err := agent.IngestSync(context.Background(), tenantID, overnightHuman())
	if err != nil {
		t.Fatal(err)
	}
	if alert.Severity != string(rank.High) || !alert.Escalated || alert.ProposedSeverity != string(rank.Low) {
		t.Fatalf("%+v", alert)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 1 {
		t.Fatal("escalated alert was not kept")
	}
}

func TestReasonerFailureStaysUnranked(t *testing.T) {
	reasoner := FuncReasoner(func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
		return Assessment{}, context.DeadlineExceeded
	})
	st, agent, tenantID := harborFixture(t, reasoner)
	alert, err := agent.IngestSync(context.Background(), tenantID, overnightHuman())
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRankFailed || alert.Severity != string(rank.Unranked) {
		t.Fatalf("%+v", alert)
	}
	if alert.RankError == "" || alert.Reason != "" {
		t.Fatalf("failure surfaced as an observation: %+v", alert)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 1 {
		t.Fatal("failed rank removed the alert")
	}
}

func TestClipFailureStaysUnranked(t *testing.T) {
	st, agent, tenantID := harborFixture(t, DemoReasoner{})
	if _, err := st.CreateCamera(NewCamera{
		SiteID:   st.mustSiteID(t, "Dock 4"),
		Name:     "Gate",
		Serial:   "GATE-1",
		ClipMode: ClipPull,
		Host:     "blackhole",
	}); err != nil {
		t.Fatal(err)
	}
	prim := overnightHuman()
	prim.Serial = "GATE-1"
	alert, err := agent.IngestSync(context.Background(), tenantID, prim)
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRankFailed || alert.Severity != string(rank.Unranked) {
		t.Fatalf("%+v", alert)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 1 {
		t.Fatal("clip failure removed the alert")
	}
}

func TestUnknownSerialStillQueues(t *testing.T) {
	st, agent, tenantID := harborFixture(t, DemoReasoner{})
	prim := overnightHuman()
	prim.Serial = "NOT-A-CAMERA"
	alert, err := agent.IngestSync(context.Background(), tenantID, prim)
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRankFailed || alert.CameraName != "NOT-A-CAMERA" {
		t.Fatalf("%+v", alert)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 1 {
		t.Fatal("unknown camera was dropped")
	}
}

func TestPullRequestsABoundedSDExport(t *testing.T) {
	var path string
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer srv.Close()

	st, agent, tenantID := harborFixture(t, FuncReasoner(func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
		return Assessment{Severity: rank.Medium, Confidence: 0.88, Reason: "A person is at the gate."}, nil
	}))
	if _, err := st.CreateCamera(NewCamera{
		SiteID:   st.mustSiteID(t, "Dock 4"),
		Name:     "Gate",
		Serial:   "GATE-1",
		ClipMode: ClipPull,
		Host:     strings.TrimPrefix(srv.URL, "http://"),
	}); err != nil {
		t.Fatal(err)
	}
	agent.Pull = PullSource{Client: srv.Client(), Scheme: "http"}
	prim := overnightHuman()
	prim.Serial = "GATE-1"
	alert, err := agent.IngestSync(context.Background(), tenantID, prim)
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRanked {
		t.Fatalf("%+v", alert)
	}
	if path != "/axis-cgi/record/export/exportrecording.cgi" {
		t.Fatalf("path %s", path)
	}
	if !strings.Contains(query, "diskid=SD_DISK") || !strings.Contains(query, "starttime=") || !strings.Contains(query, "stoptime=") {
		t.Fatalf("query %s", query)
	}
	if alert.ClipEnd.Sub(alert.ClipStart) != 15*time.Second {
		t.Fatalf("window %s", alert.ClipEnd.Sub(alert.ClipStart))
	}
}

func TestPushClipRanksWithoutAPull(t *testing.T) {
	st, agent, tenantID := harborFixture(t, FuncReasoner(func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
		if len(frame) == 0 {
			t.Fatal("empty push clip")
		}
		return Assessment{Severity: rank.High, Confidence: 0.8, Reason: "A person is at the yard camera."}, nil
	}))
	agent.PushGrace = 30 * time.Millisecond
	if _, err := st.CreateCamera(NewCamera{
		SiteID:   st.mustSiteID(t, "Dock 4"),
		Name:     "Cellular Yard",
		Serial:   "CELL-1",
		ClipMode: ClipPush,
	}); err != nil {
		t.Fatal(err)
	}
	prim := overnightHuman()
	prim.Serial = "CELL-1"
	st.PutPushClip("CELL-1", prim.OccurredAt, []byte{0xff, 0xd8, 0xff, 0xd9})
	alert, err := agent.IngestSync(context.Background(), tenantID, prim)
	if err != nil {
		t.Fatal(err)
	}
	if alert.Status != StatusRanked || alert.Severity != string(rank.High) {
		t.Fatalf("%+v", alert)
	}
}

func TestCloseLeavesTheRecord(t *testing.T) {
	st, agent, tenantID := harborFixture(t, DemoReasoner{})
	alert, err := agent.IngestSync(context.Background(), tenantID, overnightHuman())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetDisposition(alert.ID, "Ada", "close", "walked the yard", alert.OccurredAt); err != nil {
		t.Fatal(err)
	}
	if len(st.ActiveAlerts([]string{tenantID})) != 0 {
		t.Fatal("closed alert stayed in the active queue")
	}
	all := st.Alerts([]string{tenantID}, true)
	if len(all) != 1 || all[0].Disposition != DispositionClosed || all[0].Reason == "" {
		t.Fatalf("record %+v", all)
	}
}

func (s *Store) mustSiteID(t *testing.T, name string) string {
	t.Helper()
	for _, site := range s.Sites() {
		if site.Name == name {
			return site.ID
		}
	}
	t.Fatalf("site %q not found", name)
	return ""
}

func TestSeedKeepsEveryDetectionAndRanksTheRest(t *testing.T) {
	st := NewStore()
	sched := uplink.New()
	if _, err := SeedDemo(st, sched); err != nil {
		t.Fatal(err)
	}
	alerts := st.ActiveAlerts(st.TenantIDs())
	got := make([]string, 0, len(alerts))
	var escalated, failed bool
	var person string
	for _, a := range alerts {
		got = append(got, a.Severity)
		if a.Escalated {
			escalated = true
		}
		if a.Status == StatusRankFailed {
			failed = true
			if a.Reason != "" {
				t.Fatal("rank failure invented an observation")
			}
		}
		if strings.Contains(a.Reason, "person") {
			person = a.Reason
		}
	}
	want := []string{string(rank.Critical), string(rank.High), string(rank.Unranked), string(rank.Info)}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("queue %v", got)
	}
	if !escalated || !failed || person == "" {
		t.Fatalf("escalated %v failed %v person %q", escalated, failed, person)
	}
	harbor, ok := st.DispatcherByToken("demo-harbor")
	if !ok {
		t.Fatal("missing harbor dispatcher")
	}
	for _, a := range st.ActiveAlerts(harbor.TenantIDs) {
		if a.TenantName != "Harbor Logistics" {
			t.Fatalf("harbor saw %s", a.TenantName)
		}
	}
}
