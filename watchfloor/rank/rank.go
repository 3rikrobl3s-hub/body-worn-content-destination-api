// Package rank turns a vision-model proposal into the severity dispatchers see.
// Low confidence can raise a severity. It cannot lower one, and an unusable
// proposal produces no severity at all.
package rank

import (
	"errors"
	"math"
	"strings"
)

type Severity string

const (
	Critical Severity = "critical"
	High     Severity = "high"
	Medium   Severity = "medium"
	Low      Severity = "low"
	Info     Severity = "info"
	Unranked Severity = "unranked"

	// HighConfidence is the lowest confidence that keeps the model's severity.
	HighConfidence = 0.60
	// FloorConfidence is the point below which the result is at least high.
	FloorConfidence = 0.35
)

// ErrUnusable means the model output cannot be shown as a rank.
// Callers leave the alert unranked.
var ErrUnusable = errors.New("unusable assessment")

// Proposal is what the vision-language ranker returned.
type Proposal struct {
	Severity   Severity
	Confidence float64
	Reason     string
}

// Decision is the severity after the confidence policy.
type Decision struct {
	Severity   Severity
	Reason     string
	Escalated  bool
	Proposed   Severity
	Confidence float64
}

// SeverityRank reports queue urgency of the decided severity.
// Smaller is more urgent.
func (d Decision) SeverityRank() int {
	return AttentionOrder(d.Severity)
}

// AttentionOrder sorts the active queue.
// Unranked sits above routine ranked traffic so a ranker outage stays visible.
// An unknown value sorts with unranked rather than sinking to the bottom.
func AttentionOrder(s Severity) int {
	switch s {
	case Critical:
		return 0
	case High:
		return 1
	case Unranked:
		return 2
	case Medium:
		return 3
	case Low:
		return 4
	case Info:
		return 5
	default:
		return AttentionOrder(Unranked)
	}
}

var ladder = []Severity{Info, Low, Medium, High, Critical}

// Decide applies the confidence policy.
// Confidence >= 0.60 keeps the proposal.
// Confidence >= 0.35 raises it one step.
// Confidence below 0.35 raises it to at least high.
func Decide(p Proposal) (Decision, error) {
	if math.IsNaN(p.Confidence) || p.Confidence < 0 || p.Confidence > 1 {
		return Decision{}, ErrUnusable
	}
	if !isModelSeverity(p.Severity) {
		return Decision{}, ErrUnusable
	}
	reason, err := oneSentence(p.Reason)
	if err != nil {
		return Decision{}, err
	}
	out := p.Severity
	if p.Confidence < HighConfidence {
		out = stepUp(out)
		if p.Confidence < FloorConfidence && AttentionOrder(out) > AttentionOrder(High) {
			out = High
		}
	}
	return Decision{
		Severity:   out,
		Reason:     reason,
		Escalated:  out != p.Severity,
		Proposed:   p.Severity,
		Confidence: p.Confidence,
	}, nil
}

func isModelSeverity(s Severity) bool {
	switch s {
	case Critical, High, Medium, Low, Info:
		return true
	default:
		return false
	}
}

func stepUp(s Severity) Severity {
	for i, cur := range ladder {
		if cur == s {
			if i+1 < len(ladder) {
				return ladder[i+1]
			}
			return s
		}
	}
	return s
}

func oneSentence(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", ErrUnusable
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '.', '!', '?':
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '.' || s[i+1] == '!' || s[i+1] == '?' {
				sentence := strings.TrimSpace(s[:i+1])
				if sentence == "." || sentence == "!" || sentence == "?" {
					return "", ErrUnusable
				}
				return sentence, nil
			}
		}
	}
	if len(s) > 240 {
		return "", ErrUnusable
	}
	return s + ".", nil
}
