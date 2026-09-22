package accept

import (
	"sync"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/hq"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

func TestAcceptanceAlertBeforeClip(t *testing.T) {
	svc, c, _, exp, _, gate := lab(t)
	gate.release = make(chan struct{})
	gate.started = make(chan struct{})
	done := make(chan struct{})
	go func() {
		_ = c.HandleOA(camera.OAEvent{Class: "human", Zone: "north", Active: true, At: time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)})
		close(done)
	}()
	select {
	case <-gate.started:
	case <-time.After(2 * time.Second):
		t.Fatal("export did not start")
	}
	rows := svc.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipPending {
		t.Fatalf("alert not visible before clip: %+v", rows)
	}
	ev := svc.Events()
	if len(ev) != 1 || ev[0].Name != protocol.EventAlertReceived {
		t.Fatalf("%+v", ev)
	}
	close(gate.release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handle did not finish")
	}
	rows = svc.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipReady {
		t.Fatalf("%+v", rows)
	}
	if rows[0].PreRollMs != 2000 || rows[0].PostRollMs != 3000 || rows[0].LocalAlertID == "" {
		t.Fatalf("%+v", rows[0])
	}
	if exp.LastPre != 2*time.Second || exp.LastPost != 3*time.Second {
		t.Fatalf("window %s %s", exp.LastPre, exp.LastPost)
	}
	if _, ok := svc.Blob(rows[0].ObjectKey); !ok {
		t.Fatal("clip bytes missing")
	}
	names := svc.Events()
	if names[0].Name != protocol.EventAlertReceived || names[1].Name != protocol.EventClipReady || names[1].LocalAlertID != rows[0].LocalAlertID {
		t.Fatalf("%+v", names)
	}
}

func TestAcceptanceBufferDrainWithoutDuplicates(t *testing.T) {
	svc, c, ln, _, _, _ := lab(t)
	ln.on = false
	t0 := time.Date(2026, 9, 21, 4, 0, 0, 0, time.UTC)
	for i, zone := range []string{"a", "b", "c"} {
		if err := c.HandleOA(camera.OAEvent{Class: "human", Zone: zone, Active: true, At: t0.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(svc.Alerts("harbor")) != 0 {
		t.Fatal("hq saw alerts while the session was down")
	}
	if len(c.Queue.Pending()) != 3 {
		t.Fatalf("buffered %d", len(c.Queue.Pending()))
	}
	ln.on = true
	if err := c.Drain(); err != nil {
		t.Fatal(err)
	}
	rows := svc.Alerts("harbor")
	if len(rows) != 3 {
		t.Fatalf("%+v", rows)
	}
	if !rows[0].CameraTime.Equal(t0) || !rows[2].CameraTime.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("order %+v", rows)
	}
	for _, row := range rows {
		if row.ClipStatus != protocol.ClipReady {
			t.Fatalf("clip %+v", row)
		}
	}
	if err := c.Drain(); err != nil {
		t.Fatal(err)
	}
	if len(svc.Alerts("harbor")) != 3 {
		t.Fatal("drain duplicated rows")
	}
	var recovered bool
	for _, f := range svc.Faults("harbor") {
		if f.Code == "session_recovered" {
			recovered = true
		}
	}
	if !recovered {
		t.Fatal("missing session_recovered")
	}
}

func TestAcceptanceUploadAndExportFailureStayVisible(t *testing.T) {
	svc, c, _, exp, up, _ := lab(t)
	up.failPut = true
	at := time.Date(2026, 9, 21, 5, 0, 0, 0, time.UTC)
	if err := c.HandleOA(camera.OAEvent{Class: "human", Zone: "north", Active: true, At: at}); err != nil {
		t.Fatal(err)
	}
	rows := svc.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipFailed {
		t.Fatalf("%+v", rows)
	}
	if !exp.Recording() {
		t.Fatal("recording stopped after upload failure")
	}

	svc2, c2, _, exp2, _, _ := lab(t)
	exp2.Fail = true
	if err := c2.HandleOA(camera.OAEvent{Class: "human", Zone: "south", Active: true, At: at}); err != nil {
		t.Fatal(err)
	}
	rows = svc2.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipFailed {
		t.Fatalf("%+v", rows)
	}
	if !exp2.Recording() || exp2.Exports != 2 {
		t.Fatalf("exports=%d recording=%v", exp2.Exports, exp2.Recording())
	}
}

type labLink struct {
	mu  sync.Mutex
	on  bool
	id  protocol.Identity
	svc *hq.Service
}

func (l *labLink) Connected() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.on
}

func (l *labLink) Publish(topic string, body []byte) error {
	l.mu.Lock()
	on := l.on
	l.mu.Unlock()
	if !on {
		return errDown
	}
	return l.svc.Accept(l.id, topic, body)
}

type labUp struct {
	id      protocol.Identity
	svc     *hq.Service
	failPut bool
}

func (u *labUp) Ticket(localID string) (protocol.UploadTicket, error) {
	return u.svc.IssueTicket(u.id, localID, time.Minute)
}

func (u *labUp) Put(tk protocol.UploadTicket, body []byte) error {
	if u.failPut {
		return errDown
	}
	return u.svc.SaveBlob(u.id, tk.Token, tk.LocalAlertID, body)
}

type gateExp struct {
	inner   *camera.SDRecorder
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gateExp) Recording() bool  { return g.inner.Recording() }
func (g *gateExp) EnsureRecording() { g.inner.EnsureRecording() }
func (g *gateExp) Export(localID string, at time.Time, pre, post time.Duration) ([]byte, error) {
	if g.started != nil {
		g.once.Do(func() { close(g.started) })
		<-g.release
	}
	return g.inner.Export(localID, at, pre, post)
}

type errString string

func (e errString) Error() string { return string(e) }

const errDown errString = "down"

func lab(t *testing.T) (*hq.Service, *camera.Connector, *labLink, *camera.SDRecorder, *labUp, *gateExp) {
	t.Helper()
	svc := hq.NewService()
	id := protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
	ln := &labLink{on: true, id: id, svc: svc}
	up := &labUp{id: id, svc: svc}
	exp := &camera.SDRecorder{}
	gate := &gateExp{inner: exp}
	c := camera.New(camera.Config{
		ID:    id,
		Link:  ln,
		Up:    up,
		Exp:   gate,
		Queue: mustQueue(t),
		Streams: &camera.Streams{
			MosaicURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic",
			DetailURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=detail",
		},
	})
	return svc, c, ln, exp, up, gate
}

func mustQueue(t *testing.T) *camera.Queue {
	t.Helper()
	q, err := camera.OpenQueue(t.TempDir() + "/q.json")
	if err != nil {
		t.Fatal(err)
	}
	return q
}
