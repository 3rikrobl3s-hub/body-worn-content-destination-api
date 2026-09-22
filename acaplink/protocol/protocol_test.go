package protocol

import (
	"testing"
	"time"
)

func TestClipWindowAndCN(t *testing.T) {
	if PreRoll != 2*time.Second || PostRoll != 3*time.Second || ClipWindow() != 5*time.Second {
		t.Fatalf("clip window %s/%s", PreRoll, PostRoll)
	}
	if DedupeWindow != 2*time.Second || MaxClipUploads != 1 {
		t.Fatalf("defaults dedupe=%s uploads=%d", DedupeWindow, MaxClipUploads)
	}
	id, err := ParseCN("camera:harbor:dock4:yard-n")
	if err != nil {
		t.Fatal(err)
	}
	if id.TenantID != "harbor" || id.SiteID != "dock4" || id.CameraID != "yard-n" {
		t.Fatalf("%+v", id)
	}
	if id.CN() != "camera:harbor:dock4:yard-n" {
		t.Fatal(id.CN())
	}
	if _, err := ParseCN("camera:harbor:dock4"); err == nil {
		t.Fatal("expected short cn to fail")
	}
	if _, err := ParseCN("camera:a/b:s:c"); err == nil {
		t.Fatal("expected slash in cn to fail")
	}
}

func TestTopics(t *testing.T) {
	id := Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
	got := UpTopic(id, KindAlertCreated)
	want := "acap/harbor/dock4/yard-n/alert/created"
	if got != want {
		t.Fatalf("%s", got)
	}
	if KindOf(got) != KindAlertCreated {
		t.Fatal(KindOf(got))
	}
	if KindOf(UpTopic(id, KindClipReady)) != KindClipReady {
		t.Fatal("clip")
	}
	if KindOf(DownTopic(id, KindAck)) != KindAck {
		t.Fatal(DownTopic(id, KindAck))
	}
	if DownTopic(id, KindDesired) != "hq/harbor/dock4/yard-n/desired" {
		t.Fatal(DownTopic(id, KindDesired))
	}
	if KindOf(DownTopic(id, KindLive)) != KindLive {
		t.Fatal("live")
	}
}

func TestPrivateRTSP(t *testing.T) {
	if !PrivateRTSP("rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic") {
		t.Fatal("vpn")
	}
	if !PrivateRTSP("rtsp://127.0.0.1/axis-media/media.amp") {
		t.Fatal("loopback")
	}
	if PrivateRTSP("rtsp://203.0.113.10/axis-media/media.amp") {
		t.Fatal("public")
	}
	if PrivateRTSP("https://10.0.0.8/video") {
		t.Fatal("scheme")
	}
}
