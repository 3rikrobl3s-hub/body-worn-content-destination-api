// Package axis builds the camera URLs headquarters uses.
// Recording stays on the camera SD card. These URLs only name a short export
// or a live profile, and the export helper rejects anything longer than a clip.
package axis

import (
	"fmt"
	"net/url"
	"time"
)

const (
	ClipPre    = 5 * time.Second
	ClipPost   = 10 * time.Second
	ClipWindow = ClipPre + ClipPost
	MaxExport  = 20 * time.Second
)

// Window is the working copy around an event. The SD recording is untouched.
func Window(at time.Time) (start, end time.Time) {
	return at.Add(-ClipPre), at.Add(ClipPost)
}

// ExportURL is the VAPIX edge-storage export for a short interval.
// diskid is the camera SD card, which remains the system of record.
func ExportURL(host string, start, end time.Time) (string, error) {
	if host == "" {
		return "", fmt.Errorf("missing camera host")
	}
	span := end.Sub(start)
	if span <= 0 || span > MaxExport {
		return "", fmt.Errorf("export window %s is outside the %s short-clip limit", span, MaxExport)
	}
	q := url.Values{}
	q.Set("schemaversion", "1")
	q.Set("exportformat", "matroska")
	q.Set("diskid", "SD_DISK")
	q.Set("starttime", start.UTC().Format(time.RFC3339))
	q.Set("stoptime", end.UTC().Format(time.RFC3339))
	u := url.URL{
		Scheme:   "https",
		Host:     host,
		Path:     "/axis-cgi/record/export/exportrecording.cgi",
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}

// LiveURL is the browser-playable MJPEG profile for a wall tile or an inspect view.
// Bitrate is capped by the uplink scheduler; the camera stream profile must be
// configured to stay inside the same budget (160 kbps wall, 2.5 Mbps inspect).
func LiveURL(host, profile string) (string, error) {
	if host == "" {
		return "", fmt.Errorf("missing camera host")
	}
	q := url.Values{}
	switch profile {
	case "lowres":
		q.Set("resolution", "320x180")
		q.Set("fps", "4")
		q.Set("compression", "70")
	case "fullres":
		q.Set("resolution", "1920x1080")
		q.Set("fps", "10")
		q.Set("compression", "30")
	default:
		return "", fmt.Errorf("unknown profile %q", profile)
	}
	u := url.URL{
		Scheme:   "https",
		Host:     host,
		Path:     "/axis-cgi/mjpg/video.cgi",
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}
