// Package hq is the on-prem companion for the ACAP connector:
// idempotent alerts, topic ACL, upload tickets, and desired state.
package hq

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

const DevAdmin = "dev-admin"

var (
	ErrForbidden    = errors.New("forbidden")
	ErrUnauthorized = errors.New("unauthorized")
	ErrTicket       = errors.New("ticket rejected")
	ErrBadMessage   = errors.New("bad message")
)

// Alert is one durable detection. The primary key is tenant, site, camera, local id.
type Alert struct {
	TenantID     string    `json:"tenantId"`
	SiteID       string    `json:"siteId"`
	CameraID     string    `json:"cameraId"`
	LocalAlertID string    `json:"localAlertId"`
	Class        string    `json:"class"`
	Zone         string    `json:"zone"`
	CameraTime   time.Time `json:"cameraTime"`
	MonoOffsetMs int64     `json:"monoOffsetMs"`
	ClipStatus   string    `json:"clipStatus"`
	ObjectKey    string    `json:"objectKey,omitempty"`
	Bytes        int64     `json:"bytes,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	PreRollMs    int64     `json:"preRollMs,omitempty"`
	PostRollMs   int64     `json:"postRollMs,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

// Camera is the last enroll/heartbeat snapshot.
type Camera struct {
	protocol.Identity
	Firmware      string    `json:"firmware"`
	MosaicURL     string    `json:"mosaicUrl"`
	DetailURL     string    `json:"detailUrl"`
	LastHeartbeat time.Time `json:"lastHeartbeat"`
	Stale         bool      `json:"stale"`
	OAActive      bool      `json:"oaActive"`
	QueueDepth    int       `json:"queueDepth"`
	TempC         float64   `json:"tempC"`
}

// OperatorAck is the dispatch stub for alert.ack.
type OperatorAck struct {
	protocol.Identity
	LocalAlertID string    `json:"localAlertId"`
	State        string    `json:"state"`
	At           time.Time `json:"at"`
}

// Event is the internal fan-out for later ranking and UI.
type Event struct {
	Name         string `json:"name"`
	TenantID     string `json:"tenantId"`
	SiteID       string `json:"siteId"`
	CameraID     string `json:"cameraId"`
	LocalAlertID string `json:"localAlertId"`
}

// Service is the in-process HQ control plane.
type Service struct {
	mu      sync.Mutex
	alerts  map[string]Alert
	cameras map[string]Camera
	faults  []protocol.Fault
	desired map[string]protocol.DesiredState
	acks    []OperatorAck
	tickets map[string]protocol.UploadTicket
	blobs   map[string][]byte
	events  []Event
	subs    []func(Event)
	nowFn   func() time.Time
}

// NewService returns an empty control plane.
func NewService() *Service {
	return &Service{
		alerts:  map[string]Alert{},
		cameras: map[string]Camera{},
		desired: map[string]protocol.DesiredState{},
		tickets: map[string]protocol.UploadTicket{},
		blobs:   map[string][]byte{},
	}
}

// Now returns the service clock.
func (s *Service) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nowLocked()
}

// SetNow overrides the clock used for ticket expiry and staleness helpers.
func (s *Service) SetNow(fn func() time.Time) {
	s.mu.Lock()
	s.nowFn = fn
	s.mu.Unlock()
}

// Subscribe registers a fan-out listener. The callback runs without the service lock.
func (s *Service) Subscribe(fn func(Event)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

// Accept consumes one uplink message. Identity comes from the client certificate.
func (s *Service) Accept(id protocol.Identity, topic string, body []byte) error {
	s.mu.Lock()
	ev, err := s.acceptLocked(id, topic, body)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if ev != nil {
		s.emit(*ev)
	}
	return nil
}

func (s *Service) acceptLocked(id protocol.Identity, topic string, body []byte) (*Event, error) {
	if !Allows(id, topic) {
		return nil, ErrForbidden
	}
	switch protocol.KindOf(topic) {
	case protocol.KindEnroll:
		var msg protocol.Enroll
		if err := json.Unmarshal(body, &msg); err != nil {
			return nil, ErrBadMessage
		}
		msg.Identity = id
		cam := s.cameras[id.String()]
		cam.Identity = id
		cam.Firmware = msg.Firmware
		cam.MosaicURL = msg.MosaicURL
		cam.DetailURL = msg.DetailURL
		s.cameras[id.String()] = cam
		return nil, nil
	case protocol.KindHeartbeat:
		var msg protocol.Heartbeat
		if err := json.Unmarshal(body, &msg); err != nil {
			return nil, ErrBadMessage
		}
		cam := s.cameras[id.String()]
		cam.Identity = id
		at := msg.At
		if at.IsZero() {
			at = s.nowLocked()
		}
		cam.LastHeartbeat = at
		cam.Stale = false
		cam.OAActive = msg.OAActive
		cam.QueueDepth = msg.QueueDepth
		cam.TempC = msg.TempC
		s.cameras[id.String()] = cam
		return nil, nil
	case protocol.KindAlertCreated:
		var msg protocol.AlertCreated
		if err := json.Unmarshal(body, &msg); err != nil {
			return nil, ErrBadMessage
		}
		if msg.LocalAlertID == "" {
			return nil, ErrBadMessage
		}
		if _, created := s.upsertLocked(id, msg); created {
			ev := Event{
				Name:         protocol.EventAlertReceived,
				TenantID:     id.TenantID,
				SiteID:       id.SiteID,
				CameraID:     id.CameraID,
				LocalAlertID: msg.LocalAlertID,
			}
			return &ev, nil
		}
		return nil, nil
	case protocol.KindClipReady:
		var msg protocol.ClipReport
		if err := json.Unmarshal(body, &msg); err != nil {
			return nil, ErrBadMessage
		}
		if msg.LocalAlertID == "" {
			return nil, ErrBadMessage
		}
		s.attachLocked(id, msg)
		ev := Event{
			Name:         protocol.EventClipReady,
			TenantID:     id.TenantID,
			SiteID:       id.SiteID,
			CameraID:     id.CameraID,
			LocalAlertID: msg.LocalAlertID,
		}
		return &ev, nil
	case protocol.KindFault:
		var msg protocol.Fault
		if err := json.Unmarshal(body, &msg); err != nil {
			return nil, ErrBadMessage
		}
		msg.Identity = id
		if msg.At.IsZero() {
			msg.At = s.nowLocked()
		}
		s.faults = append(s.faults, msg)
		return nil, nil
	default:
		return nil, ErrBadMessage
	}
}

func (s *Service) upsertLocked(id protocol.Identity, msg protocol.AlertCreated) (Alert, bool) {
	k := alertKey(id, msg.LocalAlertID)
	if prev, ok := s.alerts[k]; ok {
		prev.Class = msg.OA.Class
		prev.Zone = msg.OA.Zone
		prev.CameraTime = msg.CameraTime
		prev.MonoOffsetMs = msg.MonoOffsetMs
		s.alerts[k] = prev
		return prev, false
	}
	row := Alert{
		TenantID:     id.TenantID,
		SiteID:       id.SiteID,
		CameraID:     id.CameraID,
		LocalAlertID: msg.LocalAlertID,
		Class:        msg.OA.Class,
		Zone:         msg.OA.Zone,
		CameraTime:   msg.CameraTime,
		MonoOffsetMs: msg.MonoOffsetMs,
		ClipStatus:   protocol.ClipPending,
	}
	s.alerts[k] = row
	return row, true
}

func (s *Service) attachLocked(id protocol.Identity, msg protocol.ClipReport) {
	k := alertKey(id, msg.LocalAlertID)
	row, ok := s.alerts[k]
	if !ok {
		row = Alert{
			TenantID:     id.TenantID,
			SiteID:       id.SiteID,
			CameraID:     id.CameraID,
			LocalAlertID: msg.LocalAlertID,
		}
	}
	row.ClipStatus = msg.ClipStatus
	row.ObjectKey = msg.ObjectKey
	row.Bytes = msg.Bytes
	row.SHA256 = msg.SHA256
	row.PreRollMs = msg.PreRollMs
	row.PostRollMs = msg.PostRollMs
	row.Reason = msg.Reason
	s.alerts[k] = row
}

// Alerts returns one tenant's alerts ordered by camera time.
func (s *Service) Alerts(tenant string) []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Alert, 0)
	for _, row := range s.alerts {
		if tenant == "" || row.TenantID == tenant {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CameraTime.Equal(out[j].CameraTime) {
			return out[i].LocalAlertID < out[j].LocalAlertID
		}
		return out[i].CameraTime.Before(out[j].CameraTime)
	})
	return out
}

// Camera returns the enroll snapshot.
func (s *Service) Camera(id protocol.Identity) (Camera, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cam, ok := s.cameras[id.String()]
	return cam, ok
}

// Faults returns faults for a tenant.
func (s *Service) Faults(tenant string) []protocol.Fault {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.Fault, 0)
	for _, f := range s.faults {
		if tenant == "" || f.TenantID == tenant {
			out = append(out, f)
		}
	}
	return out
}

// Events returns internal fan-out in arrival order.
func (s *Service) Events() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Event, len(s.events))
	copy(out, s.events)
	return out
}

// MarkStale flags cameras whose last heartbeat is older than the timeout.
// Open alerts are left in place.
func (s *Service) MarkStale(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, cam := range s.cameras {
		if cam.LastHeartbeat.IsZero() || now.Sub(cam.LastHeartbeat) > protocol.HeartbeatTimeout {
			cam.Stale = true
		} else {
			cam.Stale = false
		}
		s.cameras[k] = cam
	}
}

// SetDesired stores HQ policy for a camera.
func (s *Service) SetDesired(id protocol.Identity, d protocol.DesiredState) {
	s.mu.Lock()
	s.desired[id.String()] = d
	s.mu.Unlock()
}

// Desired returns the policy for a camera.
func (s *Service) Desired(id protocol.Identity) protocol.DesiredState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.desired[id.String()]
}

// RecordAck stores an operator ack or close. It does not delete the alert.
func (s *Service) RecordAck(a OperatorAck) {
	s.mu.Lock()
	s.acks = append(s.acks, a)
	s.mu.Unlock()
}

// Acks returns recorded operator dispositions.
func (s *Service) Acks() []OperatorAck {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]OperatorAck, len(s.acks))
	copy(out, s.acks)
	return out
}

// IssueTicket grants a short-lived PUT for one alert.
func (s *Service) IssueTicket(id protocol.Identity, localID string, ttl time.Duration) (protocol.UploadTicket, error) {
	if !id.Valid() || localID == "" {
		return protocol.UploadTicket{}, ErrTicket
	}
	if ttl <= 0 {
		ttl = protocol.TicketTTL
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return protocol.UploadTicket{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := hex.EncodeToString(buf)
	tk := protocol.UploadTicket{
		Token:        tok,
		URL:          "/v1/blobs/" + tok,
		TenantID:     id.TenantID,
		SiteID:       id.SiteID,
		CameraID:     id.CameraID,
		LocalAlertID: localID,
		Expires:      s.nowLocked().Add(ttl),
	}
	s.tickets[tok] = tk
	return tk, nil
}

// SaveBlob stores clip bytes when the ticket matches the camera and alert and has not expired.
func (s *Service) SaveBlob(id protocol.Identity, token, alertID string, body []byte) error {
	if len(body) == 0 {
		return ErrTicket
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, ok := s.tickets[token]
	if !ok || s.nowLocked().After(tk.Expires) {
		return ErrTicket
	}
	if tk.TenantID != id.TenantID || tk.SiteID != id.SiteID || tk.CameraID != id.CameraID || tk.LocalAlertID != alertID {
		return ErrTicket
	}
	s.blobs[token] = append([]byte(nil), body...)
	return nil
}

// Blob returns stored clip bytes.
func (s *Service) Blob(token string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[token]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

func (s *Service) emit(ev Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	subs := append([]func(Event){}, s.subs...)
	s.mu.Unlock()
	for _, fn := range subs {
		fn(ev)
	}
}

func (s *Service) nowLocked() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func alertKey(id protocol.Identity, localID string) string {
	return id.String() + "\x00" + localID
}

// Allows reports whether a camera certificate may publish topic.
func Allows(id protocol.Identity, topic string) bool {
	if !id.Valid() {
		return false
	}
	prefix := "acap/" + id.TenantID + "/" + id.SiteID + "/" + id.CameraID + "/"
	rest, ok := trimPrefix(topic, prefix)
	if !ok {
		return false
	}
	switch rest {
	case "enroll", "heartbeat", "fault", "alert/created", "clip/ready":
		return true
	default:
		return false
	}
}

func trimPrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || s[:len(prefix)] != prefix {
		return "", false
	}
	return s[len(prefix):], true
}
