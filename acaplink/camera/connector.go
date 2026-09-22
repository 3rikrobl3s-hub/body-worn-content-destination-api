package camera

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

// Link is the session to HQ. MQTT 5 is the production binding.
type Link interface {
	Connected() bool
	Publish(topic string, body []byte) error
}

// Uploader fetches a one-shot ticket and PUTs clip bytes.
type Uploader interface {
	Ticket(localID string) (protocol.UploadTicket, error)
	Put(ticket protocol.UploadTicket, body []byte) error
}

// Config wires one camera connector.
type Config struct {
	ID        protocol.Identity
	Link      Link
	Up        Uploader
	Exp       Exporter
	Queue     *Queue
	Bridge    *Bridge
	Streams   *Streams
	Firmware  string
	Saturated func() bool
	Now       func() time.Time
	RefNow    func() time.Time
}

// Connector is the on-camera ACAP process.
type Connector struct {
	ID       protocol.Identity
	Link     Link
	Up       Uploader
	Exp      Exporter
	Queue    *Queue
	Bridge   *Bridge
	Streams  *Streams
	Firmware string

	Saturated func() bool
	Now       func() time.Time
	RefNow    func() time.Time

	TempC      float64
	SDUsedPct  float64
	UplinkRTT  time.Duration
	UplinkLoss float64

	mu        sync.Mutex
	authOK    bool
	oaUp      bool
	oaFaulted bool
	skewFault bool
	wasDown   bool
	inFlight  int
	desired   protocol.DesiredState
	zones     []protocol.OAZone
}

// New builds a connector with recording, queue, and OA enabled.
func New(cfg Config) *Connector {
	c := &Connector{
		ID:        cfg.ID,
		Link:      cfg.Link,
		Up:        cfg.Up,
		Exp:       cfg.Exp,
		Queue:     cfg.Queue,
		Bridge:    cfg.Bridge,
		Streams:   cfg.Streams,
		Firmware:  cfg.Firmware,
		Saturated: cfg.Saturated,
		Now:       cfg.Now,
		RefNow:    cfg.RefNow,
		authOK:    true,
		oaUp:      true,
	}
	if c.Bridge == nil {
		c.Bridge = NewBridge(protocol.DedupeWindow)
	}
	if c.Exp == nil {
		c.Exp = &SDRecorder{}
	}
	if c.Streams == nil {
		c.Streams = &Streams{}
	}
	if c.Queue == nil {
		c.Queue, _ = OpenQueue("")
	}
	if c.Firmware == "" {
		c.Firmware = "axis-os"
	}
	return c
}

// Zones returns the OA zones last applied from HQ.
func (c *Connector) Zones() []protocol.OAZone {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]protocol.OAZone, len(c.zones))
	copy(out, c.zones)
	return out
}

// SetOA marks Object Analytics up or down. The down edge emits one fault.
func (c *Connector) SetOA(up bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if up {
		c.oaUp = true
		c.oaFaulted = false
		return
	}
	c.oaUp = false
	if !c.oaFaulted {
		c.oaFaulted = true
		c.faultLocked("oa_unavailable", "object analytics stopped")
	}
}

// RejectAuth stops further alert publishes and uploads and emits a fault.
func (c *Connector) RejectAuth() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.authOK = false
	c.faultLocked("enroll_rejected", "hq rejected the camera certificate")
}

// HandleOA ingests one Object Analytics event.
// When the session is up, alert.created is published before export and upload.
func (c *Connector) HandleOA(ev OAEvent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.oaUp {
		if !c.oaFaulted {
			c.oaFaulted = true
			c.faultLocked("oa_unavailable", "object analytics stopped")
		}
		return nil
	}
	alert, created, ignored := c.Bridge.Observe(ev)
	if ignored || alert == nil {
		return nil
	}
	if !created {
		return c.Queue.Touch(alert.ID, ev.At, alert.Count)
	}
	it := Item{
		LocalID:    alert.ID,
		Class:      alert.Class,
		Zone:       alert.Zone,
		CameraTime: ev.At,
		Enqueued:   ev.At,
		Last:       ev.At,
		Count:      1,
		ClipStatus: protocol.ClipPending,
	}
	c.noteSkewLocked(&it)
	if err := c.Queue.Put(it); err != nil {
		return err
	}
	if !c.connected() || !c.authOK {
		if !c.connected() {
			c.wasDown = true
		}
		c.captureLocked(&it)
		return nil
	}
	if c.wasDown {
		c.wasDown = false
		c.faultLocked("session_recovered", "uplink session restored")
	}
	c.sendAlertLocked(it)
	c.captureLocked(&it)
	c.uploadLocked(&it)
	return nil
}

// Drain republishes unacked alerts oldest-first, then uploads any held clips.
func (c *Connector) Drain() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connected() || !c.authOK {
		return nil
	}
	if c.wasDown {
		c.wasDown = false
		c.faultLocked("session_recovered", "uplink session restored")
	}
	for _, it := range c.Queue.Pending() {
		if !c.connected() {
			return nil
		}
		fresh, ok := c.Queue.Get(it.LocalID)
		if !ok || fresh.Acked {
			continue
		}
		c.sendAlertLocked(fresh)
		if fresh.ClipPath == "" && len(fresh.ClipBody) == 0 && fresh.ClipStatus != protocol.ClipFailed {
			c.captureLocked(&fresh)
		}
		c.uploadLocked(&fresh)
	}
	return nil
}

// Enroll registers stream endpoints and marks the certificate usable.
func (c *Connector) Enroll() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.authOK = true
	if !c.connected() {
		c.wasDown = true
		return errors.New("session down")
	}
	mosaicOn, _, mosaicURL, detailURL := c.Streams.Snapshot()
	msg := protocol.Enroll{
		Identity:     c.ID,
		Firmware:     c.Firmware,
		Capabilities: []string{"object-analytics", "recording", "profiles", "live"},
		MosaicURL:    mosaicURL,
		DetailURL:    detailURL,
		At:           c.now(),
	}
	if err := c.publishLocked(protocol.KindEnroll, msg); err != nil {
		return err
	}
	if !mosaicOn {
		c.Streams.Apply(protocol.DesiredState{})
	}
	return nil
}

// Heartbeat publishes health. Queue depth counts unacked alerts.
func (c *Connector) Heartbeat() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connected() || !c.authOK {
		return errors.New("session down")
	}
	_, detailOn, _, _ := c.Streams.Snapshot()
	profile := "mosaic"
	if detailOn {
		profile = "mosaic+detail"
	}
	msg := protocol.Heartbeat{
		Identity:      c.ID,
		TempC:         c.TempC,
		SDUsedPct:     c.SDUsedPct,
		SDOk:          c.Exp.Recording(),
		UplinkRTTMs:   c.UplinkRTT.Milliseconds(),
		UplinkLoss:    c.UplinkLoss,
		OAActive:      c.oaUp,
		QueueDepth:    c.Queue.Unacked(),
		ProfileStatus: profile,
		At:            c.now(),
	}
	return c.publishLocked(protocol.KindHeartbeat, msg)
}

// HandleDown applies a desired state, ack, or live command.
func (c *Connector) HandleDown(topic string, body []byte) error {
	switch protocol.KindOf(topic) {
	case protocol.KindDesired:
		var d protocol.DesiredState
		if err := json.Unmarshal(body, &d); err != nil {
			return err
		}
		return c.ApplyDesired(d)
	case protocol.KindAck:
		var a protocol.AlertAck
		if err := json.Unmarshal(body, &a); err != nil {
			return err
		}
		return c.ApplyAck(a)
	case protocol.KindLive:
		var cmd protocol.LiveCommand
		if err := json.Unmarshal(body, &cmd); err != nil {
			return err
		}
		return c.Live(cmd)
	default:
		return errors.New("unknown downlink")
	}
}

// ApplyDesired stores HQ policy. Profile URLs must be private RTSP.
func (c *Connector) ApplyDesired(d protocol.DesiredState) error {
	for _, p := range d.Profiles {
		if p.URL != "" && !protocol.PrivateRTSP(p.URL) {
			return errors.New("profile " + p.Name + " url is not a vpn rtsp endpoint")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.desired = d
	c.zones = append([]protocol.OAZone(nil), d.Zones...)
	c.Streams.Apply(d)
	return nil
}

// ApplyAck removes the alert from the pending queue. The HQ row stays.
func (c *Connector) ApplyAck(a protocol.AlertAck) error {
	return c.Queue.Ack(a.LocalAlertID)
}

// Live opens or closes a profile under the governor.
func (c *Connector) Live(cmd protocol.LiveCommand) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Streams.Live(cmd, c.saturated(), c.inFlight)
}

func (c *Connector) noteSkewLocked(it *Item) {
	if c.RefNow == nil {
		return
	}
	skew := c.now().Sub(c.RefNow())
	it.MonoOffsetMs = skew.Milliseconds()
	abs := skew
	if abs < 0 {
		abs = -abs
	}
	if abs > protocol.TimeSkewThreshold {
		if !c.skewFault {
			c.skewFault = true
			c.faultLocked("time_skew", abs.String())
		}
		return
	}
	c.skewFault = false
}

func (c *Connector) captureLocked(it *Item) {
	if it.ClipStatus == protocol.ClipFailed || it.ClipStatus == protocol.ClipReady {
		return
	}
	if it.ClipPath != "" || len(it.ClipBody) > 0 {
		return
	}
	c.Exp.EnsureRecording()
	var body []byte
	var err error
	for i := 0; i < 2; i++ {
		body, err = c.Exp.Export(it.LocalID, it.CameraTime, protocol.PreRoll, protocol.PostRoll)
		if err == nil {
			break
		}
	}
	if err != nil {
		it.ClipStatus = protocol.ClipFailed
		it.ClipReason = err.Error()
		_ = c.Queue.Put(*it)
		return
	}
	path, werr := c.writeClip(it.LocalID, body)
	if werr == nil {
		it.ClipPath = path
	}
	it.ClipBody = body
	it.ClipStatus = protocol.ClipPending
	_ = c.Queue.Put(*it)
}

func (c *Connector) uploadLocked(it *Item) {
	if !c.connected() || !c.authOK {
		return
	}
	if it.ClipStatus == protocol.ClipReady {
		return
	}
	if it.ClipStatus == protocol.ClipFailed {
		c.sendClipLocked(*it, nil)
		return
	}
	if c.Up == nil || (it.ClipPath == "" && len(it.ClipBody) == 0) {
		return
	}
	max := c.desired.MaxClipUploads
	adm := Admit(Limits{MaxClipUploads: max, Saturated: c.saturated(), ClipInFlight: c.inFlight})
	if !adm.ClipNow {
		return
	}
	c.inFlight++
	ticket, err := c.Up.Ticket(it.LocalID)
	if err != nil {
		c.inFlight--
		it.ClipStatus = protocol.ClipFailed
		it.ClipReason = err.Error()
		_ = c.Queue.Put(*it)
		c.sendClipLocked(*it, nil)
		return
	}
	body := it.ClipBody
	if len(body) == 0 && it.ClipPath != "" {
		body, err = os.ReadFile(it.ClipPath)
		if err != nil {
			c.inFlight--
			it.ClipStatus = protocol.ClipFailed
			it.ClipReason = err.Error()
			_ = c.Queue.Put(*it)
			c.sendClipLocked(*it, nil)
			return
		}
	}
	err = c.Up.Put(ticket, body)
	c.inFlight--
	if err != nil {
		it.ClipStatus = protocol.ClipFailed
		it.ClipReason = err.Error()
		_ = c.Queue.Put(*it)
		c.sendClipLocked(*it, nil)
		return
	}
	it.ClipStatus = protocol.ClipReady
	it.ObjectKey = ticket.Token
	it.ClipReason = ""
	_ = c.Queue.Put(*it)
	c.sendClipLocked(*it, body)
}

func (c *Connector) sendAlertLocked(it Item) {
	if !c.authOK || !c.connected() {
		return
	}
	msg := protocol.AlertCreated{
		Identity:     c.ID,
		LocalAlertID: it.LocalID,
		CameraTime:   it.CameraTime,
		MonoOffsetMs: it.MonoOffsetMs,
		OA: protocol.OAPrimitive{
			Class:  it.Class,
			Zone:   it.Zone,
			Active: true,
		},
		ClipStatus: protocol.ClipPending,
		At:         it.Enqueued,
	}
	if err := c.publishLocked(protocol.KindAlertCreated, msg); err != nil {
		c.wasDown = true
	}
}

// SetHealth records telemetry included on the next heartbeat.
func (c *Connector) SetHealth(tempC, sdUsedPct, uplinkLoss float64, rtt time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.TempC = tempC
	c.SDUsedPct = sdUsedPct
	c.UplinkLoss = uplinkLoss
	c.UplinkRTT = rtt
}

func (c *Connector) sendClipLocked(it Item, body []byte) {
	if !c.connected() {
		return
	}
	msg := protocol.ClipReport{
		Identity:     c.ID,
		LocalAlertID: it.LocalID,
		ClipStatus:   it.ClipStatus,
		PreRollMs:    protocol.PreRoll.Milliseconds(),
		PostRollMs:   protocol.PostRoll.Milliseconds(),
		ObjectKey:    it.ObjectKey,
		Reason:       it.ClipReason,
		At:           c.now(),
	}
	if it.ClipStatus == protocol.ClipReady {
		sum := sha256.Sum256(body)
		msg.SHA256 = hex.EncodeToString(sum[:])
		msg.Bytes = int64(len(body))
	}
	_ = c.publishLocked(protocol.KindClipReady, msg)
}

func (c *Connector) faultLocked(code, detail string) {
	msg := protocol.Fault{
		Identity: c.ID,
		Code:     code,
		Detail:   detail,
		At:       c.now(),
	}
	if c.connected() {
		_ = c.publishLocked(protocol.KindFault, msg)
	}
}

func (c *Connector) publishLocked(kind string, msg any) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return c.Link.Publish(protocol.UpTopic(c.ID, kind), b)
}

func (c *Connector) writeClip(id string, body []byte) (string, error) {
	dir := c.Queue.Dir()
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, id+".clip")
	return p, os.WriteFile(p, body, 0o600)
}

func (c *Connector) connected() bool {
	return c.Link != nil && c.Link.Connected()
}

func (c *Connector) saturated() bool {
	if c.Saturated != nil && c.Saturated() {
		return true
	}
	return c.desired.Saturated
}

func (c *Connector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
