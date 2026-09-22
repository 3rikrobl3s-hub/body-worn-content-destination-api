package camera

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

// ErrDetailShed is returned when detail live would compete with mosaic or a clip.
var ErrDetailShed = errors.New("detail live shed: mosaic preferred")

// Exporter writes a short working copy without stopping continuous recording.
type Exporter interface {
	Recording() bool
	EnsureRecording()
	Export(localID string, at time.Time, pre, post time.Duration) ([]byte, error)
}

// SDRecorder is the on-camera export path. EnsureRecording sticks on.
// Export retries are the connector's job. This type never clears the recording flag.
type SDRecorder struct {
	mu       sync.Mutex
	on       bool
	Fail     bool
	LastPre  time.Duration
	LastPost time.Duration
	Exports  int
}

// Recording reports whether continuous SD recording is on.
func (r *SDRecorder) Recording() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.on
}

// EnsureRecording turns recording on. Nothing in this package turns it off.
func (r *SDRecorder) EnsureRecording() {
	r.mu.Lock()
	r.on = true
	r.mu.Unlock()
}

// Export returns a small stand-in for the ~5s SD window.
func (r *SDRecorder) Export(localID string, at time.Time, pre, post time.Duration) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on = true
	r.Exports++
	r.LastPre = pre
	r.LastPost = post
	_ = at
	if r.Fail {
		return nil, errors.New("sd export failed")
	}
	return []byte(fmt.Sprintf("clip %s pre=%s post=%s", localID, pre, post)), nil
}

// Streams holds mosaic and detail endpoints.
type Streams struct {
	mu        sync.Mutex
	MosaicURL string
	DetailURL string
	MosaicOn  bool
	DetailOn  bool
	Profiles  []protocol.StreamProfile
}

// Apply stores HQ profiles. Mosaic stays available.
func (s *Streams) Apply(d protocol.DesiredState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Profiles = append([]protocol.StreamProfile(nil), d.Profiles...)
	s.MosaicOn = true
	for _, p := range d.Profiles {
		if p.Name == "mosaic" && p.URL != "" {
			s.MosaicURL = p.URL
		}
		if p.Name == "detail" && p.URL != "" {
			s.DetailURL = p.URL
		}
	}
}

// Live answers open/close. Detail is refused when the governor sheds it.
func (s *Streams) Live(cmd protocol.LiveCommand, saturated bool, clipInFlight int) error {
	adm := Admit(Limits{Saturated: saturated, ClipInFlight: clipInFlight})
	s.mu.Lock()
	defer s.mu.Unlock()
	switch cmd.Action {
	case "open":
		if cmd.Profile == "detail" {
			if !adm.Detail {
				s.MosaicOn = true
				return ErrDetailShed
			}
			s.DetailOn = true
		}
		if cmd.Profile == "mosaic" || cmd.Profile == "" {
			s.MosaicOn = true
		}
	case "close":
		if cmd.Profile == "detail" {
			s.DetailOn = false
		}
	}
	return nil
}

// Snapshot copies the current profile flags.
func (s *Streams) Snapshot() (mosaicOn, detailOn bool, mosaicURL, detailURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.MosaicOn, s.DetailOn, s.MosaicURL, s.DetailURL
}
