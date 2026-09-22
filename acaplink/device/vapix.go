package device

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxExport = 20 * time.Second

// VAPIX exports a short clip from the camera SD card over loopback.
type VAPIX struct {
	Base     string
	User     string
	Password string
	Client   *http.Client

	mu sync.Mutex
	on bool
}

// Recording reports whether this process still expects continuous SD recording.
func (v *VAPIX) Recording() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.on
}

// EnsureRecording marks recording as required. It does not stop an existing recording.
func (v *VAPIX) EnsureRecording() {
	v.mu.Lock()
	v.on = true
	v.mu.Unlock()
}

// ExportURL is the local edge-storage export for [start, end).
func ExportURL(base string, start, end time.Time) (string, error) {
	if strings.TrimSpace(base) == "" {
		return "", fmt.Errorf("missing vapix base")
	}
	span := end.Sub(start)
	if span <= 0 || span > maxExport {
		return "", fmt.Errorf("export window %s", span)
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/axis-cgi/record/export/exportrecording.cgi")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("schemaversion", "1")
	q.Set("exportformat", "matroska")
	q.Set("diskid", "SD_DISK")
	q.Set("starttime", start.UTC().Format(time.RFC3339))
	q.Set("stoptime", end.UTC().Format(time.RFC3339))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Export pulls the pre/post window around at.
func (v *VAPIX) Export(localID string, at time.Time, pre, post time.Duration) ([]byte, error) {
	v.EnsureRecording()
	raw, err := ExportURL(v.Base, at.Add(-pre), at.Add(post))
	if err != nil {
		return nil, err
	}
	client := v.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	if v.User != "" {
		req.SetBasicAuth(v.User, v.Password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("export %s", resp.Status)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("export empty for %s", localID)
	}
	return body, nil
}
