package hq

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

func TestIdempotentAlertAndStaleCamera(t *testing.T) {
	svc := NewService()
	id := protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
	t0 := time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)
	body := mustAlert(t, id, "la-1", t0, -10000)
	topic := protocol.UpTopic(id, protocol.KindAlertCreated)
	if err := svc.Accept(id, topic, body); err != nil {
		t.Fatal(err)
	}
	if err := svc.Accept(id, topic, body); err != nil {
		t.Fatal(err)
	}
	rows := svc.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipPending || rows[0].MonoOffsetMs != -10000 {
		t.Fatalf("%+v", rows)
	}
	if ev := svc.Events(); len(ev) != 1 || ev[0].Name != protocol.EventAlertReceived {
		t.Fatalf("%+v", ev)
	}
	clip, _ := json.Marshal(protocol.ClipReport{
		LocalAlertID: "la-1",
		ClipStatus:   protocol.ClipReady,
		Bytes:        12,
		PreRollMs:    2000,
		PostRollMs:   3000,
		ObjectKey:    "tok",
	})
	if err := svc.Accept(id, protocol.UpTopic(id, protocol.KindClipReady), clip); err != nil {
		t.Fatal(err)
	}
	rows = svc.Alerts("harbor")
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipReady || rows[0].PreRollMs != 2000 || rows[0].ObjectKey != "tok" {
		t.Fatalf("%+v", rows)
	}
	if err := svc.Accept(id, topic, body); err != nil {
		t.Fatal(err)
	}
	if rows = svc.Alerts("harbor"); rows[0].ClipStatus != protocol.ClipReady {
		t.Fatal("retry downgraded clip status")
	}

	hb, _ := json.Marshal(protocol.Heartbeat{OAActive: true, At: t0})
	if err := svc.Accept(id, protocol.UpTopic(id, protocol.KindHeartbeat), hb); err != nil {
		t.Fatal(err)
	}
	svc.MarkStale(t0.Add(44 * time.Second))
	cam, ok := svc.Camera(id)
	if !ok || cam.Stale {
		t.Fatalf("%+v", cam)
	}
	svc.MarkStale(t0.Add(46 * time.Second))
	cam, _ = svc.Camera(id)
	if !cam.Stale {
		t.Fatal("expected stale")
	}
	if len(svc.Alerts("harbor")) != 1 {
		t.Fatal("stale deleted alerts")
	}
}

func TestACLAndTickets(t *testing.T) {
	svc := NewService()
	id := protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
	other := protocol.Identity{TenantID: "harbor", SiteID: "other", CameraID: "yard-n"}
	body := mustAlert(t, id, "la-1", time.Now(), 0)
	err := svc.Accept(id, protocol.UpTopic(other, protocol.KindAlertCreated), body)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("%v", err)
	}
	if len(svc.Alerts("harbor")) != 0 {
		t.Fatal("cross-site publish stored a row")
	}

	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	svc.SetNow(func() time.Time { return now })
	tk, err := svc.IssueTicket(id, "la-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveBlob(other, tk.Token, "la-1", []byte("clip")); !errors.Is(err, ErrTicket) {
		t.Fatalf("wrong camera: %v", err)
	}
	if err := svc.SaveBlob(id, tk.Token, "other-alert", []byte("clip")); !errors.Is(err, ErrTicket) {
		t.Fatalf("wrong alert: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if err := svc.SaveBlob(id, tk.Token, "la-1", []byte("clip")); !errors.Is(err, ErrTicket) {
		t.Fatalf("expired: %v", err)
	}
	now = time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	tk, err = svc.IssueTicket(id, "la-9", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveBlob(id, tk.Token, "la-9", []byte("clip-bytes")); err != nil {
		t.Fatal(err)
	}
	got, ok := svc.Blob(tk.Token)
	if !ok || string(got) != "clip-bytes" {
		t.Fatalf("%q %v", got, ok)
	}
}

func mustAlert(t *testing.T, id protocol.Identity, local string, at time.Time, offset int64) []byte {
	t.Helper()
	b, err := json.Marshal(protocol.AlertCreated{
		Identity:     id,
		LocalAlertID: local,
		CameraTime:   at,
		MonoOffsetMs: offset,
		OA:           protocol.OAPrimitive{Class: "human", Zone: "north", Active: true},
		ClipStatus:   protocol.ClipPending,
		At:           at,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
