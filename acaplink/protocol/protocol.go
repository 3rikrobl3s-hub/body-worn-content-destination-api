// Package protocol is the ACAP ↔ HQ wire contract.
// Production transport is MQTT 5 over mutual TLS. Tests and the lab relay
// carry the same JSON without a broker.
package protocol

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

const (
	PreRoll           = 2 * time.Second
	PostRoll          = 3 * time.Second
	DedupeWindow      = 2 * time.Second
	MaxClipUploads    = 1
	TimeSkewThreshold = 5 * time.Second
	HeartbeatTimeout  = 45 * time.Second
	TicketTTL         = 15 * time.Minute

	ClipPending = "pending"
	ClipReady   = "ready"
	ClipFailed  = "failed"

	KindEnroll       = "enroll"
	KindHeartbeat    = "heartbeat"
	KindAlertCreated = "alert.created"
	KindClipReady    = "clip.ready"
	KindFault        = "fault"
	KindDesired      = "desired_state"
	KindAck          = "alert.ack"
	KindLive         = "live"

	EventAlertReceived = "alert.received"
	EventClipReady     = "alert.clip_ready"
)

// ClipWindow is the exported working copy around one detection.
func ClipWindow() time.Duration { return PreRoll + PostRoll }

// Identity is the tenant → site → camera key carried in the cert CN.
type Identity struct {
	TenantID string `json:"tenantId"`
	SiteID   string `json:"siteId"`
	CameraID string `json:"cameraId"`
}

// Valid reports whether the identity can be used as a topic path segment.
func (id Identity) Valid() bool {
	if id.TenantID == "" || id.SiteID == "" || id.CameraID == "" {
		return false
	}
	return !strings.ContainsAny(id.TenantID+id.SiteID+id.CameraID, "/:#")
}

func (id Identity) String() string {
	return id.TenantID + "/" + id.SiteID + "/" + id.CameraID
}

// ParseCN reads a client certificate common name.
// Shape: camera:{tenant}:{site}:{camera}.
func ParseCN(cn string) (Identity, error) {
	const prefix = "camera:"
	if !strings.HasPrefix(cn, prefix) {
		return Identity{}, fmt.Errorf("cert cn %q", cn)
	}
	parts := strings.Split(strings.TrimPrefix(cn, prefix), ":")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return Identity{}, fmt.Errorf("cert cn %q", cn)
	}
	id := Identity{TenantID: parts[0], SiteID: parts[1], CameraID: parts[2]}
	if !id.Valid() {
		return Identity{}, fmt.Errorf("cert cn %q", cn)
	}
	return id, nil
}

// CN is the common name HQ would put on this camera's client certificate.
func (id Identity) CN() string {
	return "camera:" + id.TenantID + ":" + id.SiteID + ":" + id.CameraID
}

// UpTopic is an ACAP → HQ topic.
func UpTopic(id Identity, kind string) string {
	base := "acap/" + id.TenantID + "/" + id.SiteID + "/" + id.CameraID
	switch kind {
	case KindAlertCreated:
		return base + "/alert/created"
	case KindClipReady:
		return base + "/clip/ready"
	default:
		return base + "/" + kind
	}
}

// DownTopic is an HQ → ACAP topic.
func DownTopic(id Identity, kind string) string {
	base := "hq/" + id.TenantID + "/" + id.SiteID + "/" + id.CameraID
	switch kind {
	case KindAck:
		return base + "/alert/ack"
	case KindDesired:
		return base + "/desired"
	case KindLive:
		return base + "/live"
	default:
		return base + "/" + kind
	}
}

// KindOf maps a topic suffix back to a message kind.
func KindOf(topic string) string {
	switch {
	case strings.HasSuffix(topic, "/alert/created"):
		return KindAlertCreated
	case strings.HasSuffix(topic, "/clip/ready"):
		return KindClipReady
	case strings.HasSuffix(topic, "/alert/ack"):
		return KindAck
	case strings.HasSuffix(topic, "/enroll"):
		return KindEnroll
	case strings.HasSuffix(topic, "/heartbeat"):
		return KindHeartbeat
	case strings.HasSuffix(topic, "/fault"):
		return KindFault
	case strings.HasSuffix(topic, "/desired"):
		return KindDesired
	case strings.HasSuffix(topic, "/live"):
		return KindLive
	default:
		return ""
	}
}

// PrivateRTSP reports whether raw is an rtsp URL on a private, loopback, or .vpn/.local host.
func PrivateRTSP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "rtsp" || u.Hostname() == "" {
		return false
	}
	host := u.Hostname()
	if strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".vpn") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback()
}

// OAPrimitive is one Object Analytics detection.
type OAPrimitive struct {
	Class  string `json:"class"`
	Zone   string `json:"zone"`
	Active bool   `json:"active"`
}

// Enroll is the camera's registration.
type Enroll struct {
	Identity
	Firmware     string    `json:"firmware"`
	Capabilities []string  `json:"capabilities"`
	MosaicURL    string    `json:"mosaicUrl"`
	DetailURL    string    `json:"detailUrl"`
	At           time.Time `json:"at"`
}

// Heartbeat is a liveness sample. HQ marks the camera stale when these stop.
type Heartbeat struct {
	Identity
	TempC         float64   `json:"tempC"`
	SDUsedPct     float64   `json:"sdUsedPct"`
	SDOk          bool      `json:"sdOk"`
	UplinkRTTMs   int64     `json:"uplinkRttMs"`
	UplinkLoss    float64   `json:"uplinkLoss"`
	OAActive      bool      `json:"oaActive"`
	QueueDepth    int       `json:"queueDepth"`
	ProfileStatus string    `json:"profileStatus"`
	At            time.Time `json:"at"`
}

// AlertCreated is published before clip upload starts.
type AlertCreated struct {
	Identity
	LocalAlertID string      `json:"localAlertId"`
	CameraTime   time.Time   `json:"cameraTime"`
	MonoOffsetMs int64       `json:"monoOffsetMs"`
	OA           OAPrimitive `json:"oa"`
	ClipStatus   string      `json:"clipStatus"`
	At           time.Time   `json:"at"`
}

// ClipReport attaches media metadata, or a failure, to an existing alert.
type ClipReport struct {
	Identity
	LocalAlertID string    `json:"localAlertId"`
	ClipStatus   string    `json:"clipStatus"`
	Bytes        int64     `json:"bytes"`
	SHA256       string    `json:"sha256,omitempty"`
	PreRollMs    int64     `json:"preRollMs"`
	PostRollMs   int64     `json:"postRollMs"`
	ObjectKey    string    `json:"objectKey,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	At           time.Time `json:"at"`
}

// Fault is a camera-originated condition. It is not an alert.
type Fault struct {
	Identity
	Code   string    `json:"code"`
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
}

// StreamProfile is a mosaic or detail endpoint HQ asked the camera to keep.
type StreamProfile struct {
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Kbps   int    `json:"kbps"`
	URL    string `json:"url,omitempty"`
}

// OAZone is detection configuration. Applying it does not drop events.
type OAZone struct {
	Name        string `json:"name"`
	Sensitivity int    `json:"sensitivity"`
}

// DesiredState is HQ's source of truth for one camera.
type DesiredState struct {
	Profiles        []StreamProfile `json:"profiles"`
	Zones           []OAZone        `json:"zones"`
	MaxClipUploads  int             `json:"maxClipUploads"`
	MaxDetailKbps   int             `json:"maxDetailKbps"`
	MosaicPreferred bool            `json:"mosaicPreferred"`
	Saturated       bool            `json:"saturated"`
	HQEndpoint      string          `json:"hqEndpoint"`
	Version         int64           `json:"version"`
}

// AlertAck mirrors an operator disposition onto the camera queue.
type AlertAck struct {
	LocalAlertID string    `json:"localAlertId"`
	State        string    `json:"state"`
	At           time.Time `json:"at"`
}

// LiveCommand opens or closes mosaic or detail.
type LiveCommand struct {
	Action  string `json:"action"`
	Profile string `json:"profile"`
}

// UploadTicket is a short-lived PUT grant for one alert's clip.
type UploadTicket struct {
	Token        string    `json:"token"`
	URL          string    `json:"url"`
	TenantID     string    `json:"tenantId"`
	SiteID       string    `json:"siteId"`
	CameraID     string    `json:"cameraId"`
	LocalAlertID string    `json:"localAlertId"`
	Expires      time.Time `json:"expires"`
}
