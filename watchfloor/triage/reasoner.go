package triage

import (
	"context"
	"errors"
	"fmt"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
)

// Reasoner proposes a severity. It does not publish, hide, or close alerts.
type Reasoner interface {
	Assess(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error)
}

// FuncReasoner adapts a function to Reasoner.
type FuncReasoner func(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error)

func (f FuncReasoner) Assess(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
	return f(ctx, sit, frame)
}

// UnavailableReasoner is the default when no model is configured.
// Every assessment fails so the alert stays unranked.
type UnavailableReasoner struct{}

func (UnavailableReasoner) Assess(context.Context, situation.Context, []byte) (Assessment, error) {
	return Assessment{}, errors.New("vision ranker is not configured")
}

// DemoReasoner is a deterministic stand-in for exercising the console.
// It is not a vision model. Low confidence on an unclassified object is
// intentional so the confidence policy has something to raise.
type DemoReasoner struct{}

func (DemoReasoner) Assess(_ context.Context, sit situation.Context, frame []byte) (Assessment, error) {
	if len(frame) == 0 {
		return Assessment{}, errors.New("no frame")
	}
	class := sit.ObjectClass
	if class == "" {
		class = "unknown"
	}
	if class == "unknown" || class == "other" {
		return Assessment{
			Severity:   rank.Low,
			Confidence: 0.22,
			Reason: fmt.Sprintf(
				"An unclassified object is visible on %s at %s at %s, and the clip does not show what it is.",
				sit.CameraName, sit.SiteName, sit.LocalTime,
			),
		}, nil
	}
	noun := class
	if class == "human" {
		noun = "person"
	}
	if !sit.ClassExpected {
		sev := rank.High
		if class == "human" && sit.Band == "unscheduled" {
			sev = rank.Critical
		}
		return Assessment{
			Severity:   sev,
			Confidence: 0.86,
			Reason: fmt.Sprintf(
				"A %s is visible on %s at %s at %s, outside the expected pattern (%s).",
				noun, sit.CameraName, sit.SiteName, sit.LocalTime, sit.Expectation,
			),
		}, nil
	}
	return Assessment{
		Severity:   rank.Info,
		Confidence: 0.90,
		Reason: fmt.Sprintf(
			"A %s is visible on %s at %s at %s, during the expected pattern (%s).",
			noun, sit.CameraName, sit.SiteName, sit.LocalTime, sit.Expectation,
		),
	}, nil
}
