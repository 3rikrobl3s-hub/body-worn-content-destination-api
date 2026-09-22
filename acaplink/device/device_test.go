package device

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

func TestParseParamsAndResident(t *testing.T) {
	got := ParseParams("root.hqconnect.HqEndpoint=https://hq.example\nroot.hqconnect.Tenant=harbor\n")
	if got["HqEndpoint"] != "https://hq.example" || got["Tenant"] != "harbor" {
		t.Fatalf("%v", got)
	}
	if !Resident("/usr/local/packages/hqconnect/hqconnect") {
		t.Fatal("expected camera path")
	}
	if Resident("/tmp/hqconnect") {
		t.Fatal("lab binary is not the installed ACAP")
	}
}

func TestFetchParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "acap" || p != "secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.RawQuery, "root.hqconnect") {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, "root.hqconnect.Site=dock4\nroot.hqconnect.Camera=yard-n\n")
	}))
	defer srv.Close()
	got, err := FetchParams(srv.Client(), srv.URL, "acap", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if got["Site"] != "dock4" || got["Camera"] != "yard-n" {
		t.Fatalf("%v", got)
	}
	var dst Settings
	ApplyParams(&dst, got)
	if dst.Site != "dock4" || dst.Camera != "yard-n" {
		t.Fatalf("%+v", dst)
	}
}

func TestLocalOAPost(t *testing.T) {
	link := &memLink{on: true}
	conn := newConn(t, link, &camera.SDRecorder{})
	srv := httptest.NewServer(OAHandler(conn.HandleOA))
	defer srv.Close()
	body := `{"class":"human","zone":"north","active":true,"occurredAt":"2026-09-21T07:10:00Z"}`
	resp, err := http.Post(srv.URL+"/object-analytics", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp.Status)
	}
	if link.count(protocol.KindAlertCreated) != 1 {
		t.Fatalf("%v", link.kinds())
	}
	var created protocol.AlertCreated
	if err := json.Unmarshal(link.message(protocol.KindAlertCreated), &created); err != nil {
		t.Fatal(err)
	}
	if created.OA.Class != "human" || created.OA.Zone != "north" {
		t.Fatalf("%+v", created)
	}
}

func TestVAPIXExportWindow(t *testing.T) {
	var got urlQuery
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		got.user, got.pass = u, p
		got.start = r.URL.Query().Get("starttime")
		got.stop = r.URL.Query().Get("stoptime")
		got.disk = r.URL.Query().Get("diskid")
		_, _ = w.Write([]byte("mkv-bytes"))
	}))
	defer srv.Close()
	v := &VAPIX{Base: srv.URL, User: "acap", Password: "secret", Client: srv.Client()}
	at := time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)
	body, err := v.Export("la-1", at, protocol.PreRoll, protocol.PostRoll)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "mkv-bytes" || !v.Recording() {
		t.Fatalf("%q recording=%v", body, v.Recording())
	}
	if got.user != "acap" || got.disk != "SD_DISK" {
		t.Fatalf("%+v", got)
	}
	if got.start != at.Add(-protocol.PreRoll).Format(time.RFC3339) || got.stop != at.Add(protocol.PostRoll).Format(time.RFC3339) {
		t.Fatalf("%+v", got)
	}
}

func TestRunEnrollsThenStops(t *testing.T) {
	link := &memLink{on: true}
	conn := newConn(t, link, &camera.SDRecorder{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, conn, "127.0.0.1:0", time.Hour) }()
	deadline := time.Now().Add(2 * time.Second)
	for link.count(protocol.KindEnroll) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("enroll did not happen")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return")
	}
	if link.count(protocol.KindHeartbeat) < 1 {
		t.Fatal("missing heartbeat")
	}
}

func TestLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := writeFile(path, []byte(`{"hq":"https://hq.example","tenant":"harbor"}`)); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.HQ != "https://hq.example" || got.Tenant != "harbor" {
		t.Fatalf("%+v", got)
	}
	missing, err := LoadFile(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || missing.HQ != "" {
		t.Fatalf("%+v %v", missing, err)
	}
}

type urlQuery struct {
	user, pass, start, stop, disk string
}

func newConn(t *testing.T, link *memLink, exp camera.Exporter) *camera.Connector {
	t.Helper()
	q, err := camera.OpenQueue(filepath.Join(t.TempDir(), "q.json"))
	if err != nil {
		t.Fatal(err)
	}
	return camera.New(camera.Config{
		ID:    protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"},
		Link:  link,
		Up:    &memUp{},
		Exp:   exp,
		Queue: q,
	})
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
	m.topics = append(m.topics, topic)
	m.bodies = append(m.bodies, append([]byte(nil), body...))
	return nil
}

func (m *memLink) count(kind string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, topic := range m.topics {
		if protocol.KindOf(topic) == kind {
			n++
		}
	}
	return n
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

type memUp struct{}

func (m *memUp) Ticket(localID string) (protocol.UploadTicket, error) {
	return protocol.UploadTicket{Token: "tok-" + localID, LocalAlertID: localID}, nil
}

func (m *memUp) Put(protocol.UploadTicket, []byte) error { return nil }
