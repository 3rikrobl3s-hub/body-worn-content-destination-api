// Package situation describes where and when a detection happened.
// The description is context for the ranker. It is not a decision to drop an alert.
package situation

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
)

// Window is a local-time band of expected object classes.
// Weekdays empty means every day. A window that crosses midnight has EndMin < StartMin.
type Window struct {
	Weekdays []time.Weekday
	StartMin int
	EndMin   int
	Classes  []string
	Label    string
}

// Pattern is the set of expected-activity windows for one site.
type Pattern struct {
	Windows []Window
}

// Recent is an earlier detection on the same camera.
type Recent struct {
	At       time.Time
	Class    string
	Scenario string
}

// Input is everything headquarters already knows before the vision model runs.
type Input struct {
	TenantName   string
	SiteName     string
	SiteKind     string
	CameraName   string
	Timezone     string
	At           time.Time
	ObjectClass  string
	Scenario     string
	ScenarioType string
	Pattern      Pattern
	Recent       []Recent
}

// Context is the snapshot handed to the vision-language ranker.
type Context struct {
	TenantName    string
	SiteName      string
	SiteKind      string
	CameraName    string
	Timezone      string
	LocalTime     string
	LocalDate     string
	Band          string
	ClassExpected bool
	Expectation   string
	ObjectClass   string
	Scenario      string
	ScenarioType  string
	RecentSummary string
}

// Assemble builds the snapshot for one detection.
func Assemble(in Input) Context {
	loc := time.UTC
	if in.Timezone != "" {
		if loaded, err := time.LoadLocation(in.Timezone); err == nil {
			loc = loaded
		}
	}
	local := in.At.In(loc)
	mins := local.Hour()*60 + local.Minute()
	class := strings.ToLower(strings.TrimSpace(in.ObjectClass))
	band := "unscheduled"
	var classes []string
	expected := false
	for _, w := range in.Pattern.Windows {
		if !w.matches(local.Weekday(), mins) {
			continue
		}
		band = w.Label
		if band == "" {
			band = "scheduled"
		}
		classes = lowerAll(w.Classes)
		expected = contains(classes, class)
		break
	}
	expectation := "no activity scheduled at this hour"
	if band != "unscheduled" {
		expectation = fmt.Sprintf("%s; expected %s", band, joinClasses(classes))
	}
	return Context{
		TenantName:    in.TenantName,
		SiteName:      in.SiteName,
		SiteKind:      in.SiteKind,
		CameraName:    in.CameraName,
		Timezone:      in.Timezone,
		LocalTime:     local.Format("15:04"),
		LocalDate:     local.Format("2006-01-02"),
		Band:          band,
		ClassExpected: expected,
		Expectation:   expectation,
		ObjectClass:   class,
		Scenario:      in.Scenario,
		ScenarioType:  in.ScenarioType,
		RecentSummary: summarize(in.Recent, loc),
	}
}

func (w Window) matches(day time.Weekday, mins int) bool {
	if len(w.Weekdays) > 0 {
		found := false
		for _, d := range w.Weekdays {
			if d == day {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if w.StartMin == w.EndMin {
		return false
	}
	if w.StartMin < w.EndMin {
		return mins >= w.StartMin && mins < w.EndMin
	}
	return mins >= w.StartMin || mins < w.EndMin
}

func summarize(recent []Recent, loc *time.Location) string {
	if len(recent) == 0 {
		return "No other events on this camera in the last six hours."
	}
	last := recent[0]
	for _, r := range recent[1:] {
		if r.At.After(last.At) {
			last = r
		}
	}
	return fmt.Sprintf("%d earlier events on this camera, most recently a %s at %s.",
		len(recent), strings.ToLower(last.Class), last.At.In(loc).Format("15:04"))
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func joinClasses(classes []string) string {
	if len(classes) == 0 {
		return "nothing in particular"
	}
	return strings.Join(classes, " and ")
}
