package situation

import (
	"strings"
	"testing"
	"time"
)

func warehousePattern() Pattern {
	return Pattern{Windows: []Window{{
		StartMin: 6 * 60,
		EndMin:   18 * 60,
		Classes:  []string{"human", "vehicle"},
		Label:    "loading shift",
	}}}
}

func TestOvernightHumanIsDescribedNotDropped(t *testing.T) {
	at := time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC) // 02:10 America/Chicago
	got := Assemble(Input{
		TenantName:   "Harbor Logistics",
		SiteName:     "Dock 4",
		SiteKind:     "warehouse",
		CameraName:   "Yard North",
		Timezone:     "America/Chicago",
		At:           at,
		ObjectClass:  "Human",
		Scenario:     "perimeter",
		ScenarioType: "objectInArea",
		Pattern:      warehousePattern(),
		Recent: []Recent{{
			At:    at.Add(-40 * time.Minute),
			Class: "vehicle",
		}},
	})
	if got.ClassExpected {
		t.Fatal("human at 02:10 was marked expected")
	}
	if got.Band != "unscheduled" {
		t.Fatalf("band %q", got.Band)
	}
	if got.LocalTime != "02:10" {
		t.Fatalf("local time %q", got.LocalTime)
	}
	if !strings.Contains(got.Expectation, "no activity scheduled") {
		t.Fatalf("expectation %q", got.Expectation)
	}
	if !strings.Contains(got.RecentSummary, "vehicle") {
		t.Fatalf("recent %q", got.RecentSummary)
	}
	if got.CameraName != "Yard North" || got.SiteName != "Dock 4" {
		t.Fatalf("identity dropped: %+v", got)
	}
}

func TestMiddayHumanMatchesTheShift(t *testing.T) {
	at := time.Date(2026, 9, 21, 15, 0, 0, 0, time.UTC) // 10:00 Chicago
	got := Assemble(Input{
		TenantName:  "Harbor Logistics",
		SiteName:    "Dock 4",
		CameraName:  "Dock Door",
		Timezone:    "America/Chicago",
		At:          at,
		ObjectClass: "vehicle",
		Pattern:     warehousePattern(),
	})
	if !got.ClassExpected {
		t.Fatal("vehicle during the loading shift was marked unexpected")
	}
	if got.Band != "loading shift" {
		t.Fatalf("band %q", got.Band)
	}
	if strings.Contains(strings.ToLower(got.Expectation), "suppress") || strings.Contains(strings.ToLower(got.RecentSummary), "suppress") {
		t.Fatal("context includes a suppress instruction")
	}
	if !strings.Contains(got.RecentSummary, "No other events") {
		t.Fatalf("recent %q", got.RecentSummary)
	}
}
