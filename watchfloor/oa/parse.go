// Package oa parses Axis Object Analytics notifications into detection primitives.
package oa

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Primitive is one on-camera detection. Active false is a clear, not an alert.
type Primitive struct {
	Serial       string
	OccurredAt   time.Time
	Scenario     string
	ScenarioType string
	ObjectClass  string
	ObjectID     string
	Active       bool
}

type wire struct {
	Serial       string          `json:"serial"`
	SerialNumber string          `json:"serialNumber"`
	OccurredAt   string          `json:"occurredAt"`
	Timestamp    string          `json:"timestamp"`
	Scenario     string          `json:"scenario"`
	ScenarioType string          `json:"scenarioType"`
	ObjectClass  string          `json:"objectClass"`
	ObjectID     string          `json:"objectId"`
	Active       json.RawMessage `json:"active"`
	Topic        string          `json:"topic"`
	Source       struct {
		Scenario     string `json:"scenario"`
		ScenarioType string `json:"scenarioType"`
	} `json:"source"`
	Data struct {
		Active      json.RawMessage `json:"active"`
		ObjectClass string          `json:"objectClass"`
		ObjectID    string          `json:"objectId"`
	} `json:"data"`
}

// Parse accepts either the normalized ingest body or an Axis event payload.
// When the payload does not say whether the detection is active, it is treated
// as a detection. An explicit inactive edge is returned with Active false.
func Parse(body []byte) (Primitive, error) {
	var w wire
	if err := json.Unmarshal(body, &w); err != nil {
		return Primitive{}, fmt.Errorf("object analytics body: %w", err)
	}
	serial := first(w.Serial, w.SerialNumber)
	if serial == "" {
		return Primitive{}, fmt.Errorf("object analytics event has no camera serial")
	}
	when, err := parseTime(first(w.OccurredAt, w.Timestamp))
	if err != nil {
		return Primitive{}, err
	}
	class := first(w.ObjectClass, w.Data.ObjectClass)
	scenario := first(w.Scenario, w.Source.Scenario)
	scenarioType := first(w.ScenarioType, w.Source.ScenarioType)
	active, ok := truth(w.Active)
	if !ok {
		active, ok = truth(w.Data.Active)
	}
	if !ok {
		active = true
	}
	return Primitive{
		Serial:       serial,
		OccurredAt:   when,
		Scenario:     scenario,
		ScenarioType: lowerFirst(scenarioType),
		ObjectClass:  strings.ToLower(strings.TrimSpace(class)),
		ObjectID:     first(w.ObjectID, w.Data.ObjectID),
		Active:       active,
	}, nil
}

func parseTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, fmt.Errorf("object analytics event has no timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("object analytics timestamp %q", v)
}

func truth(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "1", "true", "yes":
			return true, true
		case "0", "false", "no":
			return false, true
		}
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n != 0, true
	}
	return false, false
}

func first(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func lowerFirst(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
