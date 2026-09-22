package axis

import (
	"strings"
	"testing"
	"time"
)

func TestExportURLIsAShortSDWindow(t *testing.T) {
	start := time.Date(2026, 9, 21, 7, 9, 55, 0, time.UTC)
	end := start.Add(ClipWindow)
	u, err := ExportURL("10.4.1.20", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "https://10.4.1.20/axis-cgi/record/export/exportrecording.cgi") {
		t.Fatalf("url %s", u)
	}
	if !strings.Contains(u, "diskid=SD_DISK") || !strings.Contains(u, "exportformat=matroska") {
		t.Fatalf("url %s", u)
	}
	if !strings.Contains(u, "starttime=") || !strings.Contains(u, "stoptime=") {
		t.Fatalf("url %s", u)
	}
	if _, err := ExportURL("10.4.1.20", start, start.Add(time.Hour)); err == nil {
		t.Fatal("hour-long export was accepted")
	}
}

func TestLiveURLUsesTheSubstreamUnlessInspecting(t *testing.T) {
	low, err := LiveURL("10.4.1.20", "lowres")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(low, "resolution=320x180") || !strings.Contains(low, "mjpg/video.cgi") {
		t.Fatalf("low %s", low)
	}
	full, err := LiveURL("10.4.1.20", "fullres")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, "resolution=1920x1080") {
		t.Fatalf("full %s", full)
	}
	if _, err := LiveURL("10.4.1.20", "raw"); err == nil {
		t.Fatal("accepted an unknown profile")
	}
}
