package camera

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

func TestDedupeWindow(t *testing.T) {
	t0 := time.Date(2026, 9, 21, 7, 0, 0, 0, time.UTC)
	b := NewBridge(protocol.DedupeWindow)
	first, created, ignored := b.Observe(OAEvent{Class: "human", Zone: "north", Active: true, At: t0})
	if ignored || !created || first.ID == "" {
		t.Fatalf("%+v created=%v ignored=%v", first, created, ignored)
	}
	again, created, ignored := b.Observe(OAEvent{Class: "human", Zone: "north", Active: true, At: t0.Add(2 * time.Second)})
	if ignored || created || again.ID != first.ID || again.Count != 2 {
		t.Fatalf("within 2s: %+v created=%v", again, created)
	}
	other := NewBridge(protocol.DedupeWindow)
	a, _, _ := other.Observe(OAEvent{Class: "human", Zone: "north", Active: true, At: t0})
	b2, created, _ := other.Observe(OAEvent{Class: "human", Zone: "south", Active: true, At: t0.Add(time.Second)})
	if !created || b2.ID == a.ID {
		t.Fatal("other zone should be a new alert")
	}
	late := NewBridge(protocol.DedupeWindow)
	a, _, _ = late.Observe(OAEvent{Class: "human", Zone: "north", Active: true, At: t0})
	next, created, _ := late.Observe(OAEvent{Class: "human", Zone: "north", Active: true, At: t0.Add(3 * time.Second)})
	if !created || next.ID == a.ID {
		t.Fatal("after 3s should be a new alert")
	}
	clear, created, ignored := b.Observe(OAEvent{Class: "human", Zone: "north", Active: false, At: t0.Add(4 * time.Second)})
	if !ignored || created || clear != nil {
		t.Fatal("inactive is a clear")
	}
}

func TestQueueSurvivesRestartAndKeepsUnacked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.json")
	q, err := OpenQueue(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 9, 21, 7, 0, 0, 0, time.UTC)
	if err := q.Put(Item{LocalID: "la-1", Enqueued: t0, ClipStatus: protocol.ClipPending}); err != nil {
		t.Fatal(err)
	}
	if err := q.Put(Item{LocalID: "la-2", Enqueued: t0.Add(time.Second), ClipStatus: protocol.ClipPending}); err != nil {
		t.Fatal(err)
	}
	if err := q.Ack("la-1"); err != nil {
		t.Fatal(err)
	}
	if got := q.Pending(); len(got) != 1 || got[0].LocalID != "la-2" {
		t.Fatalf("%+v", got)
	}
	if err := q.Compact(); err != nil {
		t.Fatal(err)
	}
	loaded, err := OpenQueue(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.Get("la-1"); ok {
		t.Fatal("acked item should compact away")
	}
	if got := loaded.Pending(); len(got) != 1 || got[0].LocalID != "la-2" {
		t.Fatalf("unacked dropped: %+v", got)
	}
}

func TestGovernorPrefersMosaicAndAlerts(t *testing.T) {
	sat := Admit(Limits{Saturated: true, ClipInFlight: 0})
	if !sat.Alert || !sat.Mosaic || sat.Detail || sat.ClipNow || !sat.ClipDelay {
		t.Fatalf("%+v", sat)
	}
	busy := Admit(Limits{MaxClipUploads: 1, ClipInFlight: 1})
	if !busy.Alert || !busy.Mosaic || busy.Detail || busy.ClipNow || !busy.ClipDelay {
		t.Fatalf("%+v", busy)
	}
	open := Admit(Limits{ClipInFlight: 0})
	if !open.Detail || !open.ClipNow || open.ClipDelay {
		t.Fatalf("%+v", open)
	}
}

func TestAlertBeforeExportAndFailures(t *testing.T) {
	link := &memLink{on: true}
	exp := &SDRecorder{}
	watch := &watchExp{inner: exp, link: link}
	up := &memUp{}
	c := newTestConnector(t, link, up, watch)
	t0 := time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if !watch.alertBefore {
		t.Fatal("export ran before alert.created")
	}
	if exp.LastPre != protocol.PreRoll || exp.LastPost != protocol.PostRoll {
		t.Fatalf("window %s %s", exp.LastPre, exp.LastPost)
	}
	if !exp.Recording() {
		t.Fatal("recording stopped")
	}
	if up.puts != 1 {
		t.Fatalf("puts %d", up.puts)
	}
	kinds := link.kinds()
	if kinds[0] != protocol.KindAlertCreated || kinds[1] != protocol.KindClipReady {
		t.Fatalf("%v", kinds)
	}

	link2 := &memLink{on: true}
	bad := &SDRecorder{Fail: true}
	c2 := newTestConnector(t, link2, &memUp{}, bad)
	if err := c2.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if bad.Exports != 2 || !bad.Recording() {
		t.Fatalf("exports=%d recording=%v", bad.Exports, bad.Recording())
	}
	clip := link2.message(protocol.KindClipReady)
	var ready protocol.ClipReport
	if err := json.Unmarshal(clip, &ready); err != nil {
		t.Fatal(err)
	}
	if ready.ClipStatus != protocol.ClipFailed {
		t.Fatal(ready.ClipStatus)
	}
	if len(c2.Queue.Pending()) != 1 {
		t.Fatal("alert dropped on export failure")
	}

	link3 := &memLink{on: true}
	up3 := &memUp{failPut: true}
	exp3 := &SDRecorder{}
	c3 := newTestConnector(t, link3, up3, exp3)
	if err := c3.HandleOA(OAEvent{Class: "vehicle", Zone: "gate", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	var failed protocol.ClipReport
	if err := json.Unmarshal(link3.message(protocol.KindClipReady), &failed); err != nil {
		t.Fatal(err)
	}
	if failed.ClipStatus != protocol.ClipFailed || !exp3.Recording() || up3.puts != 0 {
		t.Fatalf("%+v puts=%d rec=%v", failed, up3.puts, exp3.Recording())
	}
}

func TestDedupeDoesNotSpamAndZonesDoNotFilter(t *testing.T) {
	link := &memLink{on: true}
	c := newTestConnector(t, link, &memUp{}, &SDRecorder{})
	t0 := time.Date(2026, 9, 21, 7, 0, 0, 0, time.UTC)
	if err := c.ApplyDesired(protocol.DesiredState{Zones: []protocol.OAZone{{Name: "south", Sensitivity: 50}}}); err != nil {
		t.Fatal(err)
	}
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if got := link.count(protocol.KindAlertCreated); got != 1 {
		t.Fatalf("alerts published %d", got)
	}
	if len(c.Queue.Pending()) != 1 {
		t.Fatal(c.Queue.Pending())
	}
	zones := c.Zones()
	if len(zones) != 1 || zones[0].Name != "south" {
		t.Fatalf("%+v", zones)
	}
	if err := c.ApplyDesired(protocol.DesiredState{Profiles: []protocol.StreamProfile{{Name: "detail", URL: "rtsp://203.0.113.10/live"}}}); err == nil {
		t.Fatal("public rtsp should be rejected")
	}
}

func TestBufferRestartSkewOAAndAuth(t *testing.T) {
	dir := t.TempDir()
	link := &memLink{on: false}
	q, err := OpenQueue(filepath.Join(dir, "q.json"))
	if err != nil {
		t.Fatal(err)
	}
	exp := &SDRecorder{}
	c := New(Config{ID: testID(), Link: link, Up: &memUp{}, Exp: exp, Queue: q})
	t0 := time.Date(2026, 9, 21, 8, 0, 0, 0, time.UTC)
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if len(link.kinds()) != 0 {
		t.Fatal("published while down")
	}
	if !exp.Recording() {
		t.Fatal("recording stopped while uplink was down")
	}
	loaded, err := OpenQueue(q.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Pending()) != 1 {
		t.Fatal("queue did not survive")
	}

	now := t0
	link2 := &memLink{on: true}
	c2 := newTestConnector(t, link2, &memUp{}, &SDRecorder{})
	c2.Now = func() time.Time { return now }
	c2.RefNow = func() time.Time { return now.Add(10 * time.Second) }
	if err := c2.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	var fault protocol.Fault
	if err := json.Unmarshal(link2.message(protocol.KindFault), &fault); err != nil {
		t.Fatal(err)
	}
	if fault.Code != "time_skew" {
		t.Fatal(fault.Code)
	}
	var alert protocol.AlertCreated
	if err := json.Unmarshal(link2.message(protocol.KindAlertCreated), &alert); err != nil {
		t.Fatal(err)
	}
	if alert.MonoOffsetMs != -10000 {
		t.Fatalf("offset %d", alert.MonoOffsetMs)
	}

	link3 := &memLink{on: true}
	c3 := newTestConnector(t, link3, &memUp{}, &SDRecorder{})
	c3.SetOA(false)
	if err := c3.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if link3.count(protocol.KindFault) != 1 || link3.count(protocol.KindAlertCreated) != 0 {
		t.Fatalf("%v", link3.kinds())
	}
	if len(c3.Queue.Pending()) != 0 {
		t.Fatal("fake alert")
	}

	link4 := &memLink{on: true}
	up4 := &memUp{}
	c4 := newTestConnector(t, link4, up4, &SDRecorder{})
	c4.RejectAuth()
	if err := c4.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if link4.count(protocol.KindFault) != 1 || link4.count(protocol.KindAlertCreated) != 0 || up4.puts != 0 {
		t.Fatalf("kinds=%v puts=%d", link4.kinds(), up4.puts)
	}
	if len(c4.Queue.Pending()) != 1 {
		t.Fatal("auth rejection deleted the alert")
	}
}

func TestSaturatedDelaysClipThenDrainAndAck(t *testing.T) {
	link := &memLink{on: true}
	up := &memUp{}
	c := newTestConnector(t, link, up, &SDRecorder{})
	sat := true
	c.Saturated = func() bool { return sat }
	t0 := time.Date(2026, 9, 21, 9, 0, 0, 0, time.UTC)
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if link.count(protocol.KindAlertCreated) != 1 || link.count(protocol.KindClipReady) != 0 || up.puts != 0 {
		t.Fatalf("held clip not delayed: %v puts=%d", link.kinds(), up.puts)
	}
	if err := c.Live(protocol.LiveCommand{Action: "open", Profile: "detail"}); !errors.Is(err, ErrDetailShed) {
		t.Fatal(err)
	}
	if err := c.Live(protocol.LiveCommand{Action: "open", Profile: "mosaic"}); err != nil {
		t.Fatal(err)
	}
	sat = false
	if err := c.Drain(); err != nil {
		t.Fatal(err)
	}
	if up.puts != 1 || link.count(protocol.KindClipReady) != 1 {
		t.Fatalf("puts=%d kinds=%v", up.puts, link.kinds())
	}
	var created protocol.AlertCreated
	if err := json.Unmarshal(link.message(protocol.KindAlertCreated), &created); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyAck(protocol.AlertAck{LocalAlertID: created.LocalAlertID, State: "ack"}); err != nil {
		t.Fatal(err)
	}
	if len(c.Queue.Pending()) != 0 {
		t.Fatal("ack left the alert pending")
	}
}

func TestHeartbeat(t *testing.T) {
	link := &memLink{on: true}
	c := newTestConnector(t, link, &memUp{}, &SDRecorder{})
	c.SetHealth(48, 40, 0.01, 20*time.Millisecond)
	if err := c.HandleOA(OAEvent{Class: "human", Zone: "north", Active: true, At: time.Date(2026, 9, 21, 1, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	if err := c.Heartbeat(); err != nil {
		t.Fatal(err)
	}
	var hb protocol.Heartbeat
	if err := json.Unmarshal(link.message(protocol.KindHeartbeat), &hb); err != nil {
		t.Fatal(err)
	}
	if !hb.SDOk || !hb.OAActive || hb.QueueDepth != 1 || hb.TempC != 48 {
		t.Fatalf("%+v", hb)
	}
}

func newTestConnector(t *testing.T, link *memLink, up *memUp, exp Exporter) *Connector {
	t.Helper()
	q, err := OpenQueue(filepath.Join(t.TempDir(), "q.json"))
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{
		ID:    testID(),
		Link:  link,
		Up:    up,
		Exp:   exp,
		Queue: q,
		Streams: &Streams{
			MosaicURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic",
			DetailURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=detail",
		},
	})
}

func testID() protocol.Identity {
	return protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
}

type memLink struct {
	mu     sync.Mutex
	on     bool
	topics []string
	bodies [][]byte
}

func (m *memLink) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.on
}

func (m *memLink) Publish(topic string, body []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.on {
		return errors.New("down")
	}
	m.topics = append(m.topics, topic)
	m.bodies = append(m.bodies, append([]byte(nil), body...))
	return nil
}

func (m *memLink) kinds() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.topics))
	for i, topic := range m.topics {
		out[i] = protocol.KindOf(topic)
	}
	return out
}

func (m *memLink) count(kind string) int {
	n := 0
	for _, k := range m.kinds() {
		if k == kind {
			n++
		}
	}
	return n
}

func (m *memLink) message(kind string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, topic := range m.topics {
		if protocol.KindOf(topic) == kind {
			return m.bodies[i]
		}
	}
	return nil
}

type memUp struct {
	failPut bool
	puts    int
}

func (m *memUp) Ticket(localID string) (protocol.UploadTicket, error) {
	return protocol.UploadTicket{Token: "tok-" + localID, LocalAlertID: localID}, nil
}

func (m *memUp) Put(_ protocol.UploadTicket, body []byte) error {
	if m.failPut {
		return errors.New("upload failed")
	}
	if len(body) == 0 {
		return errors.New("empty clip")
	}
	m.puts++
	return nil
}

type watchExp struct {
	inner       *SDRecorder
	link        *memLink
	alertBefore bool
}

func (w *watchExp) Recording() bool  { return w.inner.Recording() }
func (w *watchExp) EnsureRecording() { w.inner.EnsureRecording() }
func (w *watchExp) Export(localID string, at time.Time, pre, post time.Duration) ([]byte, error) {
	for _, kind := range w.link.kinds() {
		if kind == protocol.KindAlertCreated {
			w.alertBefore = true
		}
	}
	return w.inner.Export(localID, at, pre, post)
}
