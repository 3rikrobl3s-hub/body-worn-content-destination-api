package rank

import (
	"math"
	"strings"
	"testing"
)

func TestHighConfidenceKeepsProposedSeverity(t *testing.T) {
	d, err := Decide(Proposal{Severity: Low, Confidence: 0.60, Reason: "A vehicle is at the dock."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Severity != Low || d.Escalated {
		t.Fatalf("got %+v", d)
	}
	if d.Reason != "A vehicle is at the dock." {
		t.Fatalf("reason %q", d.Reason)
	}
}

func TestMidConfidenceRisesOneStep(t *testing.T) {
	cases := []struct {
		in, out Severity
	}{
		{Info, Low},
		{Low, Medium},
		{Medium, High},
		{High, Critical},
		{Critical, Critical},
	}
	for _, tc := range cases {
		d, err := Decide(Proposal{Severity: tc.in, Confidence: 0.50, Reason: "A person is at the gate."})
		if err != nil {
			t.Fatal(err)
		}
		if d.Severity != tc.out {
			t.Fatalf("%s -> %s, want %s", tc.in, d.Severity, tc.out)
		}
		if tc.in != tc.out && !d.Escalated {
			t.Fatalf("%s should be marked escalated", tc.in)
		}
		if d.SeverityRank() > AttentionOrder(tc.in) {
			t.Fatalf("confidence lowered %s to %s", tc.in, d.Severity)
		}
	}
}

func TestVeryLowConfidenceFloorsAtHigh(t *testing.T) {
	d, err := Decide(Proposal{Severity: Info, Confidence: 0.349, Reason: "An object is in the yard."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Severity != High || !d.Escalated {
		t.Fatalf("got %+v", d)
	}

	d, err = Decide(Proposal{Severity: Low, Confidence: 0, Reason: "An object is in the yard."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Severity != High {
		t.Fatalf("zero confidence got %s", d.Severity)
	}

	d, err = Decide(Proposal{Severity: Critical, Confidence: 0.1, Reason: "A person is forcing the gate."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Severity != Critical || d.Escalated {
		t.Fatalf("critical moved: %+v", d)
	}
}

func TestBoundaryAtFloor(t *testing.T) {
	d, err := Decide(Proposal{Severity: Info, Confidence: 0.35, Reason: "A person is near the door."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Severity != Low {
		t.Fatalf("0.35 should take one step, got %s", d.Severity)
	}
}

func TestUnusableAssessmentDoesNotInventARank(t *testing.T) {
	bad := []Proposal{
		{Severity: Low, Confidence: math.NaN(), Reason: "A person is there."},
		{Severity: Low, Confidence: -0.01, Reason: "A person is there."},
		{Severity: Low, Confidence: 1.01, Reason: "A person is there."},
		{Severity: Low, Confidence: 0.9, Reason: "   "},
		{Severity: "urgent", Confidence: 0.9, Reason: "A person is there."},
		{Severity: Unranked, Confidence: 0.9, Reason: "A person is there."},
	}
	for _, p := range bad {
		if _, err := Decide(p); err == nil {
			t.Fatalf("accepted unusable proposal %+v", p)
		}
	}
}

func TestReasonCollapsedToOneSentence(t *testing.T) {
	d, err := Decide(Proposal{
		Severity: Medium,
		Confidence: 0.91,
		Reason: "  A person is climbing the south fence.\nThey have a bag.  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Reason != "A person is climbing the south fence." {
		t.Fatalf("reason %q", d.Reason)
	}
	if strings.Contains(d.Reason, "bag") {
		t.Fatal("kept a second sentence")
	}
}

func TestShortReasonGainsTerminator(t *testing.T) {
	d, err := Decide(Proposal{Severity: Info, Confidence: 0.95, Reason: "A vehicle is in the marked stall"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Reason != "A vehicle is in the marked stall." {
		t.Fatalf("reason %q", d.Reason)
	}
}

func TestRamblingReasonIsUnusable(t *testing.T) {
	_, err := Decide(Proposal{Severity: Low, Confidence: 0.8, Reason: strings.Repeat("word ", 80)})
	if err == nil {
		t.Fatal("accepted a reason without a sentence boundary")
	}
}

func TestAttentionOrderKeepsUnrankedVisible(t *testing.T) {
	order := []Severity{Critical, High, Unranked, Medium, Low, Info}
	for i := 1; i < len(order); i++ {
		if AttentionOrder(order[i]) <= AttentionOrder(order[i-1]) {
			t.Fatalf("%s should sort after %s", order[i], order[i-1])
		}
	}
	if AttentionOrder("mystery") != AttentionOrder(Unranked) {
		t.Fatal("unknown severity must sort with unranked, not at the bottom")
	}
}
