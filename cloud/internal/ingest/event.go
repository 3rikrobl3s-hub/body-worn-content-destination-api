package ingest

import (
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

// CompleteRecordingEvent is the agent → cloud complete-marker contract.
// The Phase 1 edge agent writes a zero-byte `complete` marker and optionally
// offloads the container to S3. It must POST this payload once — not on
// individual object PUTs.
type CompleteRecordingEvent struct {
	Event       string         `json:"event"`
	TenantID    string         `json:"tenant_id"`
	Site        string         `json:"site"`
	Device      string         `json:"device"`
	ContainerID string         `json:"container_id"`
	Objects     []ObjectRef    `json:"objects"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

type ObjectRef struct {
	Key      string `json:"key"`
	Checksum string `json:"checksum,omitempty"`
	Size     int64  `json:"size_bytes,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

func (e CompleteRecordingEvent) Validate() error {
	if strings.TrimSpace(e.TenantID) == "" {
		return fmt.Errorf("tenant_id is required")
	}
	if _, err := uuid.Parse(e.TenantID); err != nil {
		return fmt.Errorf("tenant_id must be a UUID")
	}
	if strings.TrimSpace(e.ContainerID) == "" {
		return fmt.Errorf("container_id is required")
	}
	if strings.TrimSpace(e.Device) == "" && strings.TrimSpace(e.Site) == "" && len(e.Objects) == 0 {
		return fmt.Errorf("site, device, or objects is required")
	}
	if e.Event != "" && e.Event != "recording.complete" {
		return fmt.Errorf("event must be recording.complete")
	}
	for i, o := range e.Objects {
		if strings.TrimSpace(o.Key) == "" {
			return fmt.Errorf("objects[%d].key is required", i)
		}
	}
	return nil
}

func (e CompleteRecordingEvent) TenantUUID() uuid.UUID {
	id, _ := uuid.Parse(e.TenantID)
	return id
}

func (e CompleteRecordingEvent) SiteExternalID() string {
	if s := strings.TrimSpace(e.Site); s != "" {
		return s
	}
	if e.Metadata != nil {
		if s := strings.TrimSpace(e.Metadata["site_name"]); s != "" {
			return s
		}
		if s := strings.TrimSpace(e.Metadata["system_name"]); s != "" {
			return s
		}
	}
	return ""
}

func (e CompleteRecordingEvent) DeviceSerial() string {
	if d := strings.TrimSpace(e.Device); d != "" {
		return d
	}
	if e.Metadata != nil {
		if d := strings.TrimSpace(e.Metadata["bwc_serial_number"]); d != "" {
			return d
		}
	}
	return parseSerialFromContainer(e.ContainerID)
}

func (e CompleteRecordingEvent) ContainerType() string {
	if e.Metadata != nil {
		if t := strings.TrimSpace(e.Metadata["container_type"]); t != "" {
			return strings.ToLower(t)
		}
	}
	for _, o := range e.Objects {
		switch strings.ToLower(path.Ext(o.Key)) {
		case ".mp4":
			return "mp4"
		case ".mkv":
			return "mkv"
		}
	}
	return ""
}

func (e CompleteRecordingEvent) NormalizedObjects() []ObjectRef {
	out := make([]ObjectRef, 0, len(e.Objects))
	for _, o := range e.Objects {
		kind := strings.TrimSpace(o.Kind)
		if kind == "" {
			kind = model.ObjectKindFromName(path.Base(o.Key))
		}
		out = append(out, ObjectRef{
			Key:      strings.TrimSpace(o.Key),
			Checksum: strings.TrimSpace(o.Checksum),
			Size:     o.Size,
			Kind:     kind,
		})
	}
	return out
}

func parseSerialFromContainer(container string) string {
	// <UserID>_<BWCSerialNumber>_<TriggerOnTime>
	parts := strings.Split(container, "_")
	if len(parts) < 3 {
		return ""
	}
	return parts[1]
}
