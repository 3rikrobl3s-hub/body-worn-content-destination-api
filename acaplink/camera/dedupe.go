package camera

import (
	"fmt"
	"sync"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

// OAEvent is one local Object Analytics notification.
type OAEvent struct {
	Class  string
	Zone   string
	Active bool
	At     time.Time
}

// LocalAlert is the camera's id for a detection burst.
type LocalAlert struct {
	ID    string
	Class string
	Zone  string
	First time.Time
	Last  time.Time
	Count int
}

// Bridge folds Object Analytics events into local alerts.
// Same class and zone within the window updates the open alert.
// Inactive events are clears and produce nothing.
type Bridge struct {
	Window time.Duration
	mu     sync.Mutex
	seq    int
	open   map[string]*LocalAlert
}

// NewBridge returns a bridge with the given dedupe window.
func NewBridge(window time.Duration) *Bridge {
	if window <= 0 {
		window = protocol.DedupeWindow
	}
	return &Bridge{Window: window, open: map[string]*LocalAlert{}}
}

// Observe maps one OA event. created is false when an open alert was updated.
// ignored is true for inactive clears.
func (b *Bridge) Observe(ev OAEvent) (alert *LocalAlert, created bool, ignored bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !ev.Active {
		return nil, false, true
	}
	if b.open == nil {
		b.open = map[string]*LocalAlert{}
	}
	key := ev.Class + "\x00" + ev.Zone
	if cur, ok := b.open[key]; ok && !ev.At.Before(cur.Last) && ev.At.Sub(cur.Last) <= b.Window {
		cur.Last = ev.At
		cur.Count++
		cp := *cur
		return &cp, false, false
	}
	b.seq++
	a := &LocalAlert{
		ID:    fmt.Sprintf("la-%d", b.seq),
		Class: ev.Class,
		Zone:  ev.Zone,
		First: ev.At,
		Last:  ev.At,
		Count: 1,
	}
	b.open[key] = a
	cp := *a
	return &cp, true, false
}
