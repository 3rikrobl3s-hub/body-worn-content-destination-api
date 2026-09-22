package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

func demoServer(t *testing.T) *httptest.Server {
	t.Helper()
	st := triage.NewStore()
	sched := uplink.New()
	agent, err := triage.SeedDemo(st, sched)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{
		Store:        st,
		Agent:        agent,
		Sched:        sched,
		AdminToken:   "admin-test",
		ReasonerName: "demo",
		Demo:         true,
		Deployment:   "Northline Protective",
	}
	return httptest.NewServer(srv.Handler())
}

func authed(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func login(t *testing.T, base string, client *http.Client, token string) {
	t.Helper()
	res, err := client.Post(base+"/api/v1/session", "application/json", strings.NewReader(`{"token":"`+token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("login %d %s", res.StatusCode, b)
	}
}

func getJSON(t *testing.T, client *http.Client, url string, dest any) *http.Response {
	t.Helper()
	res, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if dest != nil && res.StatusCode < 300 {
		if err := json.Unmarshal(body, dest); err != nil {
			t.Fatalf("json %s: %v body %s", url, err, body)
		}
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	return res
}

func TestQueueIsSeveritySortedAndScoped(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var page struct {
		Alerts []alertDTO `json:"alerts"`
	}
	res := getJSON(t, sup, ts.URL+"/api/v1/alerts", &page)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	got := make([]string, len(page.Alerts))
	var failed, escalated bool
	for i, a := range page.Alerts {
		got[i] = a.Severity
		if a.Status == triage.StatusRankFailed {
			failed = true
			if a.Reason != "" {
				t.Fatal("unranked alert carried an observation")
			}
		}
		if a.Escalated {
			escalated = true
		}
	}
	want := "critical,high,unranked,info"
	if strings.Join(got, ",") != want {
		t.Fatalf("queue %v", got)
	}
	if !failed || !escalated {
		t.Fatalf("failed %v escalated %v", failed, escalated)
	}

	harbor := authed(t)
	login(t, ts.URL, harbor, "demo-harbor")
	var scoped struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, harbor, ts.URL+"/api/v1/alerts", &scoped)
	if len(scoped.Alerts) == 0 {
		t.Fatal("harbor queue empty")
	}
	var metroID string
	for _, a := range page.Alerts {
		if a.TenantName == "Metro Retail" {
			metroID = a.ID
		}
		for _, h := range scoped.Alerts {
			if h.ID == a.ID && a.TenantName != "Harbor Logistics" {
				t.Fatalf("harbor listed %s", a.TenantName)
			}
		}
	}
	res, err := harbor.Get(ts.URL + "/api/v1/alerts/" + metroID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-tenant alert %d", res.StatusCode)
	}
}

func TestIngestPublishesUnrankedBeforeTheModelReturns(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	body := `{"serial":"DOCK-1","occurredAt":"2026-09-21T07:40:00Z","scenario":"perimeter","scenarioType":"objectInArea","objectClass":"human","active":true}`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest/object-analytics", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer demo-ingest-harbor")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("ingest %d %s", res.StatusCode, b)
	}
	var alert alertDTO
	if err := json.NewDecoder(res.Body).Decode(&alert); err != nil {
		t.Fatal(err)
	}
	if alert.Status != triage.StatusUnranked || alert.Severity != "unranked" {
		t.Fatalf("response waited for a rank: %+v", alert)
	}
}

func TestInactiveEdgeIsNotAnAlert(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var before struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts", &before)
	body := `{"serial":"YARD-N","occurredAt":"2026-09-21T07:50:00Z","objectClass":"human","active":false}`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest/object-analytics", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer demo-ingest-harbor")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var ack struct {
		AlertCreated bool `json:"alertCreated"`
	}
	if err := json.NewDecoder(res.Body).Decode(&ack); err != nil {
		t.Fatal(err)
	}
	if ack.AlertCreated {
		t.Fatal("a clear became an alert")
	}
	var after struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts", &after)
	if len(after.Alerts) != len(before.Alerts) {
		t.Fatalf("queue grew from %d to %d", len(before.Alerts), len(after.Alerts))
	}
}

func TestCloseKeepsTheRecord(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var page struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts", &page)
	id := page.Alerts[0].ID
	res, err := sup.Post(ts.URL+"/api/v1/alerts/"+id+"/disposition", "application/json", strings.NewReader(`{"action":"close","note":"walked the yard"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("close %d", res.StatusCode)
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts", &page)
	for _, a := range page.Alerts {
		if a.ID == id {
			t.Fatal("closed alert stayed in the active queue")
		}
	}
	var all struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts?scope=all", &all)
	found := false
	for _, a := range all.Alerts {
		if a.ID == id && a.Disposition == triage.DispositionClosed {
			found = true
		}
	}
	if !found {
		t.Fatal("closed alert was deleted")
	}
}

func TestClipIsTenantScoped(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var page struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts", &page)
	var clip string
	var tenant string
	for _, a := range page.Alerts {
		if a.ClipURL != "" && a.TenantName == "Harbor Logistics" {
			clip = a.ClipURL
			tenant = a.TenantName
			break
		}
	}
	if clip == "" {
		t.Fatal("no working clip")
	}
	res, err := http.Get(ts.URL + clip)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("open clip %d", res.StatusCode)
	}
	metro := authed(t)
	login(t, ts.URL, metro, "demo-metro")
	res, err = metro.Get(ts.URL + clip)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("metro fetched %s clip: %d", tenant, res.StatusCode)
	}
	res, err = sup.Get(ts.URL + clip)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("supervisor clip %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "image/") && !strings.Contains(ct, "video/") && ct != "application/octet-stream" {
		t.Fatalf("content type %s", ct)
	}
	if res.Header.Get("X-Watchfloor-Evidence") != "working-copy" {
		t.Fatal("clip was not labeled as a working copy")
	}
}

func TestCellularWallKeepsEveryTileAndPausesTheTail(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var cams struct {
		Cameras []cameraDTO `json:"cameras"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/cameras", &cams)
	var ids []string
	for _, c := range cams.Cameras {
		if c.SiteName == "Prairie Cellular Yard" {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) != 80 {
		t.Fatalf("prairie cameras %d", len(ids))
	}
	payload, _ := json.Marshal(map[string]any{"cameraIds": ids, "profile": "lowres"})
	res, err := sup.Post(ts.URL+"/api/v1/wall/watch", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var wall watchResponse
	if err := json.NewDecoder(res.Body).Decode(&wall); err != nil {
		t.Fatal(err)
	}
	if len(wall.Tiles) != 80 {
		t.Fatalf("wall dropped tiles: %d", len(wall.Tiles))
	}
	live, _ := uplink.PlannedBudget(20000)
	granted, paused, used := 0, 0, 0
	for _, tile := range wall.Tiles {
		switch tile.Profile {
		case uplink.LowRes:
			granted++
			used += tile.Kbps
		case uplink.Paused:
			paused++
			if tile.Note == "" {
				t.Fatal("paused tile has no reason")
			}
		default:
			t.Fatalf("profile %s", tile.Profile)
		}
	}
	if granted != live/uplink.LowResKbps || paused != 80-granted {
		t.Fatalf("granted %d paused %d", granted, paused)
	}
	if used > live {
		t.Fatalf("used %d over %d", used, live)
	}
	var pausedID string
	for _, tile := range wall.Tiles {
		if tile.Profile == uplink.Paused {
			pausedID = tile.CameraID
			break
		}
	}
	liveRes, err := sup.Get(ts.URL + "/media/live/" + pausedID)
	if err != nil {
		t.Fatal(err)
	}
	liveRes.Body.Close()
	if liveRes.Header.Get("X-Watchfloor-Profile") != uplink.Paused {
		t.Fatalf("paused camera was pulled: %s", liveRes.Header.Get("X-Watchfloor-Profile"))
	}
}

func TestAdminTenantIsIsolatedFromOtherDispatchers(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	admin := &http.Client{}
	post := func(path string, body string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer admin-test")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode >= 300 {
			t.Fatalf("%s %d %v", path, res.StatusCode, out)
		}
		return out
	}
	tenant := post("/api/v1/admin/tenants", `{"name":"Cedar Clinics"}`)
	site := post("/api/v1/admin/sites", `{"tenantId":"`+tenant["id"].(string)+`","name":"Clinic A","timezone":"America/Chicago","kind":"clinic","medium":"cellular","capacityKbps":20000}`)
	post("/api/v1/admin/cameras", `{"siteId":"`+site["id"].(string)+`","name":"Lobby","serial":"CEDAR-1","clipMode":"sim"}`)
	post("/api/v1/admin/patterns", `{"siteId":"`+site["id"].(string)+`","windows":[{"startMin":480,"endMin":1020,"classes":["human"],"label":"clinic day"}]}`)
	key := post("/api/v1/admin/ingest-keys", `{"tenantId":"`+tenant["id"].(string)+`"}`)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest/object-analytics", strings.NewReader(`{"serial":"CEDAR-1","occurredAt":"2026-09-21T04:00:00Z","objectClass":"human","scenario":"lobby","scenarioType":"objectInArea","active":true}`))
	req.Header.Set("Authorization", "Bearer "+key["token"].(string))
	res, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest %d", res.StatusCode)
	}

	harbor := authed(t)
	login(t, ts.URL, harbor, "demo-harbor")
	var scoped struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, harbor, ts.URL+"/api/v1/alerts", &scoped)
	for _, a := range scoped.Alerts {
		if a.TenantName == "Cedar Clinics" {
			t.Fatal("harbor saw a new tenant")
		}
	}
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var all struct {
		Alerts []alertDTO `json:"alerts"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/alerts?scope=all", &all)
	// The event ranks asynchronously. It must be present even if still unranked.
	found := false
	for _, a := range all.Alerts {
		if a.TenantName == "Cedar Clinics" {
			found = true
		}
	}
	if !found {
		t.Fatal("supervisor did not see the new tenant's detection")
	}
}

func TestSignOutReleasesLiveGrants(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	sup := authed(t)
	login(t, ts.URL, sup, "demo-supervisor")
	var cams struct {
		Cameras []cameraDTO `json:"cameras"`
	}
	getJSON(t, sup, ts.URL+"/api/v1/cameras", &cams)
	var id string
	for _, c := range cams.Cameras {
		if c.DefaultWall {
			id = c.ID
			break
		}
	}
	res, err := sup.Post(ts.URL+"/api/v1/wall/watch", "application/json", strings.NewReader(`{"cameraIds":["`+id+`"],"profile":"lowres"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/session", nil)
	res, err = sup.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("logout %d", res.StatusCode)
	}
	again := authed(t)
	login(t, ts.URL, again, "demo-supervisor")
	var wall watchResponse
	getJSON(t, again, ts.URL+"/api/v1/wall", &wall)
	if len(wall.Tiles) != 0 {
		t.Fatalf("sign-out left %d live grants", len(wall.Tiles))
	}
}

func TestConsoleShellIsServed(t *testing.T) {
	ts := demoServer(t)
	defer ts.Close()
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Watchfloor") {
		t.Fatalf("console %d", res.StatusCode)
	}
}
