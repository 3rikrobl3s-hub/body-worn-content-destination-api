package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	RecordingPending    = "pending"
	RecordingProcessing = "processing"
	RecordingReady      = "ready"
	RecordingFailed     = "failed"

	JobPending  = "pending"
	JobRunning  = "running"
	JobRetrying = "retrying"
	JobSucceeded = "succeeded"
	JobFailed   = "failed"

	StepPending   = "pending"
	StepRunning   = "running"
	StepSucceeded = "succeeded"
	StepFailed    = "failed"
	StepSkipped   = "skipped"

	StepVerifyObjects = "verify_objects"
	StepFFProbe       = "ffprobe"
	StepRemux         = "remux"
	StepThumbnail     = "thumbnail"
	StepTwelveLabs    = "twelvelabs_index"

	ObjectKindClip      = "clip"
	ObjectKindKey       = "key"
	ObjectKindBookmark  = "bookmark"
	ObjectKindGNSS      = "gnss"
	ObjectKindComplete  = "complete"
	ObjectKindRemux     = "remux"
	ObjectKindThumbnail = "thumbnail"

	ProviderTwelveLabs     = "twelvelabs"
	ExternalKindIndex      = "index"
	ExternalKindAsset      = "asset"
	ExternalKindIndexed    = "indexed_asset"
	ExternalKindAnalyze    = "analyze_task"
	ExternalKindSummary    = "summary"
)

// Pipeline is the ordered ingest sequence for a completed recording.
var Pipeline = []string{
	StepVerifyObjects,
	StepFFProbe,
	StepRemux,
	StepThumbnail,
	StepTwelveLabs,
}

type Tenant struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Site struct {
	ID         uuid.UUID `json:"id"`
	TenantID   uuid.UUID `json:"tenant_id"`
	ExternalID string    `json:"external_id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Device struct {
	ID           uuid.UUID  `json:"id"`
	TenantID     uuid.UUID  `json:"tenant_id"`
	SiteID       *uuid.UUID `json:"site_id,omitempty"`
	SerialNumber string     `json:"serial_number"`
	Name         string     `json:"name"`
	Model        string     `json:"model"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type Recording struct {
	ID                  uuid.UUID  `json:"id"`
	TenantID            uuid.UUID  `json:"tenant_id"`
	SiteID              *uuid.UUID `json:"site_id,omitempty"`
	DeviceID            *uuid.UUID `json:"device_id,omitempty"`
	ContainerID         string     `json:"container_id"`
	Status              string     `json:"status"`
	ContainerType       string     `json:"container_type,omitempty"`
	DurationMS          *int64     `json:"duration_ms,omitempty"`
	VideoCodec          string     `json:"video_codec,omitempty"`
	RemuxObjectKey      string     `json:"remux_object_key,omitempty"`
	ThumbnailObjectKey  string     `json:"thumbnail_object_key,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type RecordingObject struct {
	ID          uuid.UUID `json:"id"`
	TenantID    uuid.UUID `json:"tenant_id"`
	RecordingID uuid.UUID `json:"recording_id"`
	ObjectKey   string    `json:"object_key"`
	Checksum    string    `json:"checksum,omitempty"`
	SizeBytes   int64     `json:"size_bytes,omitempty"`
	Kind        string    `json:"kind"`
	CreatedAt   time.Time `json:"created_at"`
}

type IngestJob struct {
	ID          uuid.UUID  `json:"id"`
	TenantID    uuid.UUID  `json:"tenant_id"`
	RecordingID uuid.UUID  `json:"recording_id"`
	Status      string     `json:"status"`
	CurrentStep string     `json:"current_step"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"max_attempts"`
	LastError   string     `json:"last_error,omitempty"`
	NextRetryAt *time.Time `json:"next_retry_at,omitempty"`
	LockedAt    *time.Time `json:"locked_at,omitempty"`
	LockedBy    string     `json:"locked_by,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Steps       []IngestJobStep `json:"steps,omitempty"`
}

type IngestJobStep struct {
	ID         uuid.UUID  `json:"id"`
	TenantID   uuid.UUID  `json:"tenant_id"`
	JobID      uuid.UUID  `json:"job_id"`
	Step       string     `json:"step"`
	Status     string     `json:"status"`
	Detail     string     `json:"detail,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type ExternalID struct {
	ID          uuid.UUID `json:"id"`
	TenantID    uuid.UUID `json:"tenant_id"`
	RecordingID uuid.UUID `json:"recording_id"`
	Provider    string    `json:"provider"`
	Kind        string    `json:"kind"`
	ExternalID  string    `json:"external_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func NewPipelineSteps(tenantID, jobID uuid.UUID, now time.Time) []IngestJobStep {
	steps := make([]IngestJobStep, 0, len(Pipeline))
	for _, name := range Pipeline {
		steps = append(steps, IngestJobStep{
			ID:       uuid.New(),
			TenantID: tenantID,
			JobID:    jobID,
			Step:     name,
			Status:   StepPending,
		})
	}
	return steps
}

func ObjectKindFromName(name string) string {
	switch {
	case hasSuffixFold(name, ".mkv"), hasSuffixFold(name, ".mp4"), hasSuffixFold(name, ".mov"):
		return ObjectKindClip
	case hasSuffixFold(name, ".key"):
		return ObjectKindKey
	case hasPrefixFold(name, "bookmark_"):
		return ObjectKindBookmark
	case hasSuffixFold(name, "_gpstrail.json"):
		return ObjectKindGNSS
	case name == "complete":
		return ObjectKindComplete
	default:
		return "object"
	}
}

func hasSuffixFold(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return equalFold(s[len(s)-len(suffix):], suffix)
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return equalFold(s[:len(prefix)], prefix)
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
