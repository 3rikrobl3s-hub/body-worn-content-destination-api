package oa

import (
	"testing"
	"time"
)

func TestParseNormalizedDetection(t *testing.T) {
	body := []byte(`{
		"serial": "B8A44F100001",
		"occurredAt": "2026-09-21T07:10:00Z",
		"scenario": "perimeter",
		"scenarioType": "objectInArea",
		"objectClass": "Human",
		"objectId": "42",
		"active": true
	}`)
	got, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Serial != "B8A44F100001" || got.ObjectClass != "human" || !got.Active {
		t.Fatalf("%+v", got)
	}
	if !got.OccurredAt.Equal(time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)) {
		t.Fatalf("time %s", got.OccurredAt)
	}
}

func TestParseAxisObjectAnalyticsEvent(t *testing.T) {
	body := []byte(`{
		"serialNumber": "B8A44F100001",
		"timestamp": "2026-09-21T07:10:04Z",
		"topic": "tns1:RuleEngine/ObjectAnalytics/Device1Scenario1",
		"source": {"scenario": "1", "scenarioType": "ObjectInArea"},
		"data": {"active": "1", "objectClass": "Vehicle", "objectId": "9"}
	}`)
	got, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.ObjectClass != "vehicle" || got.ScenarioType != "objectInArea" || !got.Active {
		t.Fatalf("%+v", got)
	}
	if got.Scenario != "1" {
		t.Fatalf("scenario %q", got.Scenario)
	}
}

func TestMissingActiveIsTreatedAsADetection(t *testing.T) {
	got, err := Parse([]byte(`{"serial":"ABC","occurredAt":"2026-09-21T07:10:00Z","objectClass":"human"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Active {
		t.Fatal("omitted active flag was treated as a clear")
	}
}

func TestInactiveEdgeParsesAsClear(t *testing.T) {
	got, err := Parse([]byte(`{"serial":"ABC","occurredAt":"2026-09-21T07:10:00Z","objectClass":"human","active":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Active {
		t.Fatal("expected a clear")
	}
}

func TestRejectsPayloadWithoutACamera(t *testing.T) {
	if _, err := Parse([]byte(`{"objectClass":"human"}`)); err == nil {
		t.Fatal("accepted an event with no serial")
	}
}
