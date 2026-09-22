// Package uplink admits live views and clip pulls against each site's backhaul.
// Remote sites have no appliance that could shape traffic, so headquarters
// refuses to open a pull the uplink cannot carry.
package uplink

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

type Medium string

const (
	Cellular     Medium = "cellular"
	PointToPoint Medium = "p2p"

	// Headroom keeps the plan at 70% of the configured capacity so bursts
	// and TCP overhead have somewhere to go.
	HeadroomNum = 70
	HeadroomDen = 100
	// ClipReserveNum is the share of the plan held back for event clips.
	ClipReserveNum = 25
	ClipReserveDen = 100

	LowResKbps   = 160
	FullResKbps  = 2500
	ClipPullKbps = 2000

	LowRes  = "lowres"
	FullRes = "fullres"
	Paused  = "paused"

	ReasonPaused          = "paused: site uplink budget"
	ReasonFullResFallback = "full resolution does not fit this uplink; showing the low-resolution substream"
)

var (
	ErrUnknownUplink = errors.New("unknown uplink")
	ErrClipBudget    = errors.New("uplink cannot carry a clip pull")
)

// Link is one site backhaul. CapacityKbps is the usable average, not the peak.
type Link struct {
	ID           string
	Medium       Medium
	CapacityKbps int
}

// PlannedBudget splits a link into live-wall and clip-pull budgets.
func PlannedBudget(capacityKbps int) (liveKbps, clipKbps int) {
	planned := capacityKbps * HeadroomNum / HeadroomDen
	clipKbps = planned * ClipReserveNum / ClipReserveDen
	liveKbps = planned - clipKbps
	return liveKbps, clipKbps
}

// View is the admission result for one camera.
// A paused view stays on the wall; it does not open a pull.
type View struct {
	CameraID string
	Profile  string
	Kbps     int
	Note     string
}

// LinkUse is the current plan for one uplink.
type LinkUse struct {
	ID             string
	Medium         Medium
	CapacityKbps   int
	LiveBudgetKbps int
	LiveUsedKbps   int
	ClipBudgetKbps int
	ClipsInFlight  int
	Granted        int
	Paused         int
}

type Scheduler struct {
	mu    sync.Mutex
	cond  *sync.Cond
	seq   uint64
	links map[string]*linkState
	owner map[string]string
}

type linkState struct {
	link    Link
	cameras map[string]*camGrant
	clips   int
}

type camGrant struct {
	id       string
	viewers  map[string]string
	order    uint64
	admitted string
	kbps     int
	note     string
}

func New() *Scheduler {
	s := &Scheduler{
		links: map[string]*linkState{},
		owner: map[string]string{},
	}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Scheduler) Register(l Link) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.links[l.ID]; ok {
		st.link = l
		st.rebalance()
		s.cond.Broadcast()
		return
	}
	s.links[l.ID] = &linkState{link: l, cameras: map[string]*camGrant{}}
}

// Watch asks for a shared pull of cameraID on the site uplink.
// Every viewer of the same camera shares one pull. The granted profile is the
// highest request that still fits. Callers that do not fit receive a paused view.
func (s *Scheduler) Watch(uplinkID, cameraID, viewerID, profile string) (View, error) {
	if profile != LowRes && profile != FullRes {
		return View{}, fmt.Errorf("unknown profile %q", profile)
	}
	if cameraID == "" || viewerID == "" {
		return View{}, errors.New("camera and viewer are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.links[uplinkID]
	if !ok {
		return View{}, ErrUnknownUplink
	}
	if owner, ok := s.owner[cameraID]; ok && owner != uplinkID {
		return View{}, fmt.Errorf("camera %s is on uplink %s", cameraID, owner)
	}
	c, ok := st.cameras[cameraID]
	if !ok {
		s.seq++
		c = &camGrant{id: cameraID, viewers: map[string]string{}, order: s.seq}
		st.cameras[cameraID] = c
		s.owner[cameraID] = uplinkID
	}
	c.viewers[viewerID] = profile
	st.rebalance()
	return c.view(), nil
}

// ReleaseViewer drops every camera a dispatcher was watching.
// Shared pulls stay up while another dispatcher remains.
func (s *Scheduler) ReleaseViewer(viewerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.links {
		changed := false
		for camID, c := range st.cameras {
			if _, ok := c.viewers[viewerID]; !ok {
				continue
			}
			delete(c.viewers, viewerID)
			changed = true
			if len(c.viewers) == 0 {
				delete(st.cameras, camID)
				delete(s.owner, camID)
			}
		}
		if changed {
			st.rebalance()
		}
	}
}

// Release drops one viewer. The pull stays up while any viewer remains.
func (s *Scheduler) Release(cameraID, viewerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	uplinkID, ok := s.owner[cameraID]
	if !ok {
		return
	}
	st := s.links[uplinkID]
	c := st.cameras[cameraID]
	if c == nil {
		return
	}
	delete(c.viewers, viewerID)
	if len(c.viewers) == 0 {
		delete(st.cameras, cameraID)
		delete(s.owner, cameraID)
	}
	st.rebalance()
}

// ViewerCameras returns the admissions currently held by one dispatcher.
func (s *Scheduler) ViewerCameras(viewerID string) []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, 0)
	for _, st := range s.links {
		for _, c := range st.cameras {
			if _, ok := c.viewers[viewerID]; ok {
				out = append(out, c.view())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CameraID < out[j].CameraID })
	return out
}

// Camera returns the current admission for a camera another viewer already opened.
func (s *Scheduler) Camera(id string) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	uplinkID, ok := s.owner[id]
	if !ok {
		return View{}, false
	}
	c := s.links[uplinkID].cameras[id]
	if c == nil {
		return View{}, false
	}
	return c.view(), true
}

func (s *Scheduler) Snapshot(id string) LinkUse {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.links[id]
	if !ok {
		return LinkUse{ID: id}
	}
	live, clip := PlannedBudget(st.link.CapacityKbps)
	use := LinkUse{
		ID:             st.link.ID,
		Medium:         st.link.Medium,
		CapacityKbps:   st.link.CapacityKbps,
		LiveBudgetKbps: live,
		ClipBudgetKbps: clip,
		ClipsInFlight:  st.clips,
	}
	for _, c := range st.cameras {
		switch c.admitted {
		case LowRes, FullRes:
			use.Granted++
			use.LiveUsedKbps += c.kbps
		case Paused:
			use.Paused++
		}
	}
	return use
}

// AcquireClip reserves a short-clip pull from the link's clip budget.
// The returned function releases the reservation. It is safe to call once.
func (s *Scheduler) AcquireClip(ctx context.Context, uplinkID string) (func(), error) {
	s.mu.Lock()
	wake := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			s.cond.Broadcast()
			s.mu.Unlock()
		case <-wake:
		}
	}()
	defer close(wake)
	defer s.mu.Unlock()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st, ok := s.links[uplinkID]
		if !ok {
			return nil, ErrUnknownUplink
		}
		_, clipBudget := PlannedBudget(st.link.CapacityKbps)
		if clipBudget < ClipPullKbps {
			return nil, ErrClipBudget
		}
		if st.clips < maxConcurrentClips(st.link.Medium) && (st.clips+1)*ClipPullKbps <= clipBudget {
			st.clips++
			var once sync.Once
			return func() {
				once.Do(func() {
					s.mu.Lock()
					st.clips--
					if st.clips < 0 {
						st.clips = 0
					}
					s.cond.Broadcast()
					s.mu.Unlock()
				})
			}, nil
		}
		s.cond.Wait()
	}
}

func maxConcurrentClips(m Medium) int {
	if m == PointToPoint {
		return 3
	}
	return 1
}

func (l *linkState) rebalance() {
	live, _ := PlannedBudget(l.link.CapacityKbps)
	type item struct {
		c       *camGrant
		desired string
		rank    int
	}
	items := make([]item, 0, len(l.cameras))
	for _, c := range l.cameras {
		if len(c.viewers) == 0 {
			continue
		}
		desired := LowRes
		for _, p := range c.viewers {
			if p == FullRes {
				desired = FullRes
			}
		}
		rank := 1
		if desired == FullRes {
			rank = 0
		}
		items = append(items, item{c: c, desired: desired, rank: rank})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].rank != items[j].rank {
			return items[i].rank < items[j].rank
		}
		return items[i].c.order < items[j].c.order
	})
	used := 0
	for _, it := range items {
		cost := LowResKbps
		profile := LowRes
		note := ""
		if it.desired == FullRes {
			cost = FullResKbps
			profile = FullRes
		}
		if used+cost <= live {
			it.c.admitted = profile
			it.c.kbps = cost
			it.c.note = note
			used += cost
			continue
		}
		if it.desired == FullRes && used+LowResKbps <= live {
			it.c.admitted = LowRes
			it.c.kbps = LowResKbps
			it.c.note = ReasonFullResFallback
			used += LowResKbps
			continue
		}
		it.c.admitted = Paused
		it.c.kbps = 0
		it.c.note = ReasonPaused
	}
}

func (c *camGrant) view() View {
	return View{CameraID: c.id, Profile: c.admitted, Kbps: c.kbps, Note: c.note}
}
