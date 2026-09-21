package triage

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

// Store is the headquarters record of tenants, cameras, and alerts.
// Video evidence stays on camera SD cards; Clip is only the working copy.
type Store struct {
	mu          sync.Mutex
	tenants     map[string]Tenant
	sites       map[string]Site
	cameras     map[string]Camera
	bySerial    map[string]string
	patterns    map[string]situation.Pattern
	alerts      map[string]Alert
	dispatchers map[string]Dispatcher
	byToken     map[string]string
	ingest      map[string]string
	pushes      map[string][]pushClip
	recent      map[string][]situation.Recent
	ingested    int
	ranked      int
	failed      int
}

type pushClip struct {
	At   time.Time
	Body []byte
}

func NewStore() *Store {
	return &Store{
		tenants:     map[string]Tenant{},
		sites:       map[string]Site{},
		cameras:     map[string]Camera{},
		bySerial:    map[string]string{},
		patterns:    map[string]situation.Pattern{},
		alerts:      map[string]Alert{},
		dispatchers: map[string]Dispatcher{},
		byToken:     map[string]string{},
		ingest:      map[string]string{},
		pushes:      map[string][]pushClip{},
		recent:      map[string][]situation.Recent{},
	}
}

func newID(prefix string) string {
	raw := strings.ReplaceAll(uuid.NewString(), "-", "")
	if len(raw) > 12 {
		raw = raw[:12]
	}
	return prefix + "_" + raw
}

func (s *Store) CreateTenant(name string) (Tenant, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Tenant{}, fmt.Errorf("tenant name is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := Tenant{ID: newID("tenant"), Name: name}
	s.tenants[t.ID] = t
	return t, nil
}

func (s *Store) TenantIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.tenants))
	for id := range s.tenants {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (s *Store) CreateSite(in NewSite) (Site, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Site{}, fmt.Errorf("site name is required")
	}
	if in.CapacityKbps <= 0 {
		return Site{}, fmt.Errorf("uplink capacity must be positive")
	}
	medium := uplink.Medium(in.Medium)
	if medium != uplink.Cellular && medium != uplink.PointToPoint {
		return Site{}, fmt.Errorf("uplink medium must be cellular or p2p")
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return Site{}, fmt.Errorf("timezone %q: %w", in.Timezone, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tenant, ok := s.tenants[in.TenantID]
	if !ok {
		return Site{}, fmt.Errorf("unknown tenant")
	}
	id := newID("site")
	site := Site{
		ID:         id,
		TenantID:   tenant.ID,
		TenantName: tenant.Name,
		Name:       strings.TrimSpace(in.Name),
		Timezone:   in.Timezone,
		Kind:       in.Kind,
		Uplink: uplink.Link{
			ID:           id,
			Medium:       medium,
			CapacityKbps: in.CapacityKbps,
		},
	}
	s.sites[id] = site
	return site, nil
}

func (s *Store) Sites() []Site {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Site, 0, len(s.sites))
	for _, site := range s.sites {
		out = append(out, site)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) SetPattern(siteID string, pattern situation.Pattern) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sites[siteID]; !ok {
		return fmt.Errorf("unknown site")
	}
	s.patterns[siteID] = pattern
	return nil
}

func (s *Store) CreateCamera(in NewCamera) (Camera, error) {
	if strings.TrimSpace(in.Serial) == "" || strings.TrimSpace(in.Name) == "" {
		return Camera{}, fmt.Errorf("camera name and serial are required")
	}
	mode := in.ClipMode
	if mode == "" {
		mode = ClipSim
	}
	switch mode {
	case ClipSim, ClipPull, ClipPush:
	default:
		return Camera{}, fmt.Errorf("clip mode must be sim, pull, or push")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	site, ok := s.sites[in.SiteID]
	if !ok {
		return Camera{}, fmt.Errorf("unknown site")
	}
	key := site.TenantID + "|" + in.Serial
	if _, exists := s.bySerial[key]; exists {
		return Camera{}, fmt.Errorf("serial %s already registered for this tenant", in.Serial)
	}
	cam := Camera{
		ID:          newID("cam"),
		SiteID:      site.ID,
		TenantID:    site.TenantID,
		UplinkID:    site.Uplink.ID,
		Name:        strings.TrimSpace(in.Name),
		Serial:      strings.TrimSpace(in.Serial),
		Host:        in.Host,
		ClipMode:    mode,
		DefaultWall: in.DefaultWall,
	}
	s.cameras[cam.ID] = cam
	s.bySerial[key] = cam.ID
	return cam, nil
}

func (s *Store) Camera(id string) (Camera, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cam, ok := s.cameras[id]
	return cam, ok
}

func (s *Store) Cameras(tenantIDs []string) []Camera {
	allow := setOf(tenantIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Camera, 0)
	for _, cam := range s.cameras {
		if allow[cam.TenantID] {
			out = append(out, cam)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SiteID != out[j].SiteID {
			return out[i].SiteID < out[j].SiteID
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *Store) CreateDispatcher(name string, tenantIDs []string, all bool, token string) (Dispatcher, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Dispatcher{}, fmt.Errorf("dispatcher name is required")
	}
	if token == "" {
		token = newID("tok")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !all {
		for _, id := range tenantIDs {
			if _, ok := s.tenants[id]; !ok {
				return Dispatcher{}, fmt.Errorf("unknown tenant %s", id)
			}
		}
	}
	if _, exists := s.byToken[token]; exists {
		return Dispatcher{}, fmt.Errorf("dispatcher token already exists")
	}
	d := Dispatcher{
		ID:         newID("disp"),
		Name:       name,
		Token:      token,
		TenantIDs:  append([]string(nil), tenantIDs...),
		AllTenants: all,
	}
	s.dispatchers[d.ID] = d
	s.byToken[token] = d.ID
	return d, nil
}

func (s *Store) DispatcherByToken(token string) (Dispatcher, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byToken[token]
	if !ok {
		return Dispatcher{}, false
	}
	d := s.dispatchers[id]
	d.TenantIDs = append([]string(nil), d.TenantIDs...)
	return d, true
}

func (s *Store) CreateIngestKey(tenantID, token string) (string, error) {
	if token == "" {
		token = newID("ingest")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tenants[tenantID]; !ok {
		return "", fmt.Errorf("unknown tenant")
	}
	if _, exists := s.ingest[token]; exists {
		return "", fmt.Errorf("ingest token already exists")
	}
	s.ingest[token] = tenantID
	return token, nil
}

func (s *Store) TenantByIngestToken(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.ingest[token]
	return id, ok
}

// CreateFromPrimitive publishes an unranked alert immediately.
// An unknown serial is still published against the ingesting tenant.
func (s *Store) CreateFromPrimitive(tenantID string, p oa.Primitive) (Alert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tenant, ok := s.tenants[tenantID]
	if !ok {
		return Alert{}, fmt.Errorf("unknown tenant")
	}
	now := time.Now().UTC()
	occurred := p.OccurredAt
	if occurred.IsZero() {
		occurred = now
	}
	alert := Alert{
		ID:           newID("alert"),
		TenantID:     tenant.ID,
		TenantName:   tenant.Name,
		Serial:       p.Serial,
		OccurredAt:   occurred.UTC(),
		ReceivedAt:   now,
		ObjectClass:  p.ObjectClass,
		Scenario:     p.Scenario,
		ScenarioType: p.ScenarioType,
		Status:       StatusUnranked,
		Severity:     string(rank.Unranked),
		Disposition:  DispositionOpen,
		CameraName:   p.Serial,
		SiteName:     "Unassigned",
	}
	if id, ok := s.bySerial[tenantID+"|"+p.Serial]; ok {
		cam := s.cameras[id]
		site := s.sites[cam.SiteID]
		alert.CameraID = cam.ID
		alert.CameraName = cam.Name
		alert.SiteID = site.ID
		alert.SiteName = site.Name
		s.recent[cam.ID] = append(s.recent[cam.ID], situation.Recent{
			At:       alert.OccurredAt,
			Class:    p.ObjectClass,
			Scenario: p.Scenario,
		})
		if len(s.recent[cam.ID]) > 32 {
			s.recent[cam.ID] = s.recent[cam.ID][len(s.recent[cam.ID])-32:]
		}
	}
	s.alerts[alert.ID] = alert
	s.ingested++
	return alert, nil
}

func (s *Store) situationInput(alert Alert, cam Camera) situation.Input {
	site := s.sites[cam.SiteID]
	recent := make([]situation.Recent, 0)
	for _, r := range s.recent[cam.ID] {
		if !r.At.Before(alert.OccurredAt) {
			continue
		}
		if alert.OccurredAt.Sub(r.At) > 6*time.Hour {
			continue
		}
		recent = append(recent, r)
	}
	if len(recent) > 8 {
		recent = recent[len(recent)-8:]
	}
	return situation.Input{
		TenantName:   alert.TenantName,
		SiteName:     site.Name,
		SiteKind:     site.Kind,
		CameraName:   cam.Name,
		Timezone:     site.Timezone,
		At:           alert.OccurredAt,
		ObjectClass:  alert.ObjectClass,
		Scenario:     alert.Scenario,
		ScenarioType: alert.ScenarioType,
		Pattern:      s.patterns[site.ID],
		Recent:       recent,
	}
}

func (s *Store) Alert(id string) (Alert, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok {
		return Alert{}, false
	}
	return copyAlert(a, true), true
}

func (s *Store) ActiveAlerts(tenantIDs []string) []Alert {
	return s.Alerts(tenantIDs, false)
}

func (s *Store) Alerts(tenantIDs []string, includeClosed bool) []Alert {
	allow := setOf(tenantIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Alert, 0)
	for _, a := range s.alerts {
		if !allow[a.TenantID] {
			continue
		}
		if !includeClosed && a.Disposition == DispositionClosed {
			continue
		}
		out = append(out, copyAlert(a, false))
	}
	sort.Slice(out, func(i, j int) bool {
		ri := rank.AttentionOrder(rank.Severity(out[i].Severity))
		rj := rank.AttentionOrder(rank.Severity(out[j].Severity))
		if ri != rj {
			return ri < rj
		}
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.After(out[j].OccurredAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Store) MarkFailed(id, note string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok || a.Status == StatusRanked {
		return
	}
	a.Status = StatusRankFailed
	a.Severity = string(rank.Unranked)
	a.RankError = note
	a.Reason = ""
	s.alerts[id] = a
	s.failed++
}

func (s *Store) MarkRanked(id string, decision rank.Decision, sit situation.Context, clip Clip, reasonerName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok {
		return
	}
	a.Status = StatusRanked
	a.Severity = string(decision.Severity)
	a.ProposedSeverity = string(decision.Proposed)
	a.Confidence = decision.Confidence
	a.HasConfidence = true
	a.Escalated = decision.Escalated
	a.Reason = decision.Reason
	a.RankError = ""
	a.Reasoner = reasonerName
	a.Expectation = sit.Expectation
	a.RecentSummary = sit.RecentSummary
	a.LocalTime = sit.LocalTime
	a.Band = sit.Band
	a.Clip = append([]byte(nil), clip.Body...)
	a.ClipContentType = clip.ContentType
	a.ClipStart = clip.Start
	a.ClipEnd = clip.End
	a.ClipSource = clip.Source
	s.alerts[id] = a
	s.ranked++
}

func (s *Store) SetDisposition(id, by, action, note string, at time.Time) (Alert, error) {
	var disp string
	switch action {
	case "acknowledge":
		disp = DispositionAcknowledged
	case "dispatch":
		disp = DispositionDispatched
	case "close":
		disp = DispositionClosed
	default:
		return Alert{}, fmt.Errorf("disposition must be acknowledge, dispatch, or close")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok {
		return Alert{}, fmt.Errorf("unknown alert")
	}
	a.Disposition = disp
	a.DispositionBy = by
	a.DispositionNote = note
	a.DispositionAt = at.UTC()
	s.alerts[id] = a
	return copyAlert(a, false), nil
}

func (s *Store) PutPushClip(serial string, at time.Time, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushes[serial] = append(s.pushes[serial], pushClip{
		At:   at,
		Body: append([]byte(nil), body...),
	})
}

func (s *Store) takePushClip(serial string, at time.Time) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clips := s.pushes[serial]
	best := -1
	var bestDelta time.Duration
	for i, c := range clips {
		d := c.At.Sub(at)
		if d < 0 {
			d = -d
		}
		if d > 30*time.Second {
			continue
		}
		if best == -1 || d < bestDelta {
			best = i
			bestDelta = d
		}
	}
	if best == -1 {
		return nil, false
	}
	body := clips[best].Body
	s.pushes[serial] = append(clips[:best], clips[best+1:]...)
	return body, true
}

func (s *Store) Clip(id string) (Alert, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok || len(a.Clip) == 0 {
		return Alert{}, false
	}
	return copyAlert(a, true), true
}

func (s *Store) Counts() (ingested, ranked, failed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ingested, s.ranked, s.failed
}

func (s *Store) Dispatchers() []Dispatcher {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Dispatcher, 0, len(s.dispatchers))
	for _, d := range s.dispatchers {
		d.TenantIDs = append([]string(nil), d.TenantIDs...)
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func copyAlert(a Alert, withClip bool) Alert {
	if !withClip || len(a.Clip) == 0 {
		a.Clip = nil
		return a
	}
	a.Clip = append([]byte(nil), a.Clip...)
	return a
}

func setOf(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
