package triage

import (
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

const (
	ClipSim  = "sim"
	ClipPull = "pull"
	ClipPush = "push"

	StatusUnranked   = "unranked"
	StatusRanked     = "ranked"
	StatusRankFailed = "rank_failed"

	DispositionOpen         = "open"
	DispositionAcknowledged = "acknowledged"
	DispositionDispatched   = "dispatched"
	DispositionClosed       = "closed"
)

// Tenant is one client of the security firm.
type Tenant struct {
	ID   string
	Name string
}

// Site is a remote location with a single backhaul.
type Site struct {
	ID         string
	TenantID   string
	TenantName string
	Name       string
	Timezone   string
	Kind       string
	Uplink     uplink.Link
}

// Camera is an Axis device. ClipMode is sim, pull, or push.
// Pull is for addressable links. Push is for outbound-only cellular.
type Camera struct {
	ID          string
	SiteID      string
	TenantID    string
	UplinkID    string
	Name        string
	Serial      string
	Host        string
	ClipMode    string
	DefaultWall bool
}

// Dispatcher is a person at headquarters. AllTenants is the floor supervisor.
type Dispatcher struct {
	ID         string
	Name       string
	Token      string
	TenantIDs  []string
	AllTenants bool
}

// Alert is one detection. The ranker updates it in place and never removes it.
type Alert struct {
	ID               string
	TenantID         string
	TenantName       string
	SiteID           string
	SiteName         string
	CameraID         string
	CameraName       string
	Serial           string
	OccurredAt       time.Time
	ReceivedAt       time.Time
	ObjectClass      string
	Scenario         string
	ScenarioType     string
	Status           string
	Severity         string
	ProposedSeverity string
	Confidence       float64
	HasConfidence    bool
	Escalated        bool
	Reason           string
	RankError        string
	Reasoner         string
	Disposition      string
	DispositionBy    string
	DispositionNote  string
	DispositionAt    time.Time
	Expectation      string
	RecentSummary    string
	LocalTime        string
	Band             string
	ClipContentType  string
	Clip             []byte
	ClipStart        time.Time
	ClipEnd          time.Time
	ClipSource       string
}

// NewSite is the registration input for a client location.
type NewSite struct {
	TenantID     string
	Name         string
	Timezone     string
	Kind         string
	Medium       string
	CapacityKbps int
}

// NewCamera is the registration input for an Axis camera.
type NewCamera struct {
	SiteID      string
	Name        string
	Serial      string
	Host        string
	ClipMode    string
	DefaultWall bool
}

// Assessment is a vision-language proposal before the confidence policy.
type Assessment struct {
	Severity   rank.Severity
	Confidence float64
	Reason     string
}
