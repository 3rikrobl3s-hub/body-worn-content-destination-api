package triage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/axis"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/media"
)

// Clip is the short working copy around an event.
type Clip struct {
	Body        []byte
	ContentType string
	Start       time.Time
	End         time.Time
	Source      string
}

// ClipSource retrieves that working copy. Implementations must not export the
// full SD recording.
type ClipSource interface {
	Fetch(ctx context.Context, cam Camera, at time.Time) (Clip, error)
}

// SimClip draws a preview at headquarters. It does not touch a camera.
type SimClip struct{}

func (SimClip) Fetch(_ context.Context, cam Camera, at time.Time) (Clip, error) {
	start, end := axis.Window(at)
	return Clip{
		Body:        media.JPEG(cam.Name, int(at.Unix()), int(at.UnixNano()%1000), false),
		ContentType: "image/jpeg",
		Start:       start,
		End:         end,
		Source:      "sim",
	}, nil
}

// PullSource downloads a bounded export from an addressable camera.
type PullSource struct {
	Client *http.Client
	Scheme string
}

func (p PullSource) Fetch(ctx context.Context, cam Camera, at time.Time) (Clip, error) {
	if cam.Host == "" || cam.Host == "blackhole" {
		return Clip{}, fmt.Errorf("camera %s is not reachable for a pull", cam.Serial)
	}
	start, end := axis.Window(at)
	raw, err := axis.ExportURL(cam.Host, start, end)
	if err != nil {
		return Clip{}, err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Clip{}, err
	}
	if p.Scheme != "" {
		u.Scheme = p.Scheme
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Clip{}, err
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Clip{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Clip{}, fmt.Errorf("camera export returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Clip{}, err
	}
	if len(body) == 0 {
		return Clip{}, fmt.Errorf("camera export was empty")
	}
	ctype := resp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	return Clip{Body: body, ContentType: ctype, Start: start, End: end, Source: "pull"}, nil
}
