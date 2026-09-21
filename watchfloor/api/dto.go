package api

import (
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

type alertDTO struct {
	ID               string    `json:"id"`
	TenantID         string    `json:"tenantId"`
	TenantName       string    `json:"tenantName"`
	SiteID           string    `json:"siteId"`
	SiteName         string    `json:"siteName"`
	CameraID         string    `json:"cameraId"`
	CameraName       string    `json:"cameraName"`
	Serial           string    `json:"serial"`
	OccurredAt       time.Time `json:"occurredAt"`
	ObjectClass      string    `json:"objectClass"`
	Scenario         string    `json:"scenario"`
	ScenarioType     string    `json:"scenarioType"`
	Status           string    `json:"status"`
	Severity         string    `json:"severity"`
	ProposedSeverity string    `json:"proposedSeverity,omitempty"`
	Confidence       *float64  `json:"confidence,omitempty"`
	Escalated        bool      `json:"escalated"`
	Reason           string    `json:"reason"`
	RankError        string    `json:"rankError,omitempty"`
	Reasoner         string    `json:"reasoner,omitempty"`
	Disposition      string    `json:"disposition"`
	DispositionBy    string    `json:"dispositionBy,omitempty"`
	Expectation      string    `json:"expectation,omitempty"`
	RecentSummary    string    `json:"recentSummary,omitempty"`
	LocalTime        string    `json:"localTime,omitempty"`
	Band             string    `json:"band,omitempty"`
	ClipURL          string    `json:"clipUrl,omitempty"`
}

type cameraDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SiteID      string `json:"siteId"`
	SiteName    string `json:"siteName"`
	TenantName  string `json:"tenantName"`
	Serial      string `json:"serial"`
	ClipMode    string `json:"clipMode"`
	DefaultWall bool   `json:"defaultWall"`
	UplinkID    string `json:"uplinkId"`
}

type tileDTO struct {
	CameraID   string `json:"cameraId"`
	Name       string `json:"name"`
	SiteName   string `json:"siteName"`
	TenantName string `json:"tenantName"`
	Profile    string `json:"profile"`
	Kbps       int    `json:"kbps"`
	Note       string `json:"note,omitempty"`
	MediaURL   string `json:"mediaUrl"`
}

type uplinkDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Medium         string `json:"medium"`
	CapacityKbps   int    `json:"capacityKbps"`
	LiveBudgetKbps int    `json:"liveBudgetKbps"`
	LiveUsedKbps   int    `json:"liveUsedKbps"`
	Granted        int    `json:"granted"`
	Paused         int    `json:"paused"`
	ClipsInFlight  int    `json:"clipsInFlight"`
}

type watchResponse struct {
	Tiles   []tileDTO   `json:"tiles"`
	Uplinks []uplinkDTO `json:"uplinks"`
}

func toAlert(a triage.Alert) alertDTO {
	d := alertDTO{
		ID:               a.ID,
		TenantID:         a.TenantID,
		TenantName:       a.TenantName,
		SiteID:           a.SiteID,
		SiteName:         a.SiteName,
		CameraID:         a.CameraID,
		CameraName:       a.CameraName,
		Serial:           a.Serial,
		OccurredAt:       a.OccurredAt,
		ObjectClass:      a.ObjectClass,
		Scenario:         a.Scenario,
		ScenarioType:     a.ScenarioType,
		Status:           a.Status,
		Severity:         a.Severity,
		ProposedSeverity: a.ProposedSeverity,
		Escalated:        a.Escalated,
		Reason:           a.Reason,
		RankError:        a.RankError,
		Reasoner:         a.Reasoner,
		Disposition:      a.Disposition,
		DispositionBy:    a.DispositionBy,
		Expectation:      a.Expectation,
		RecentSummary:    a.RecentSummary,
		LocalTime:        a.LocalTime,
		Band:             a.Band,
	}
	if a.HasConfidence {
		c := a.Confidence
		d.Confidence = &c
	}
	if a.Status == triage.StatusRanked {
		d.ClipURL = "/media/clips/" + a.ID
	}
	return d
}

func toUplink(name string, use uplink.LinkUse) uplinkDTO {
	return uplinkDTO{
		ID:             use.ID,
		Name:           name,
		Medium:         string(use.Medium),
		CapacityKbps:   use.CapacityKbps,
		LiveBudgetKbps: use.LiveBudgetKbps,
		LiveUsedKbps:   use.LiveUsedKbps,
		Granted:        use.Granted,
		Paused:         use.Paused,
		ClipsInFlight:  use.ClipsInFlight,
	}
}
