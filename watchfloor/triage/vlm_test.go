package triage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
)

func TestPromptCarriesTheSceneAndForbidsSuppression(t *testing.T) {
	sit := situation.Context{
		TenantName:    "Harbor Logistics",
		SiteName:      "Dock 4",
		CameraName:    "Yard North",
		LocalTime:     "02:10",
		Expectation:   "no activity scheduled at this hour",
		ObjectClass:   "human",
		Scenario:      "perimeter",
		RecentSummary: "No other events on this camera in the last six hours.",
	}
	got := BuildPrompt(sit)
	for _, part := range []string{"Yard North", "Dock 4", "02:10", "no activity scheduled", "human", "perimeter"} {
		if !strings.Contains(got, part) {
			t.Fatalf("prompt missing %q:\n%s", part, got)
		}
	}
	lower := strings.ToLower(got)
	if !strings.Contains(lower, "never") || !strings.Contains(lower, "one sentence") {
		t.Fatalf("prompt does not constrain the ranker:\n%s", got)
	}
}

func TestVLMParsesAFencedAssessment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Fatal("missing key")
		}
		w.Header().Set("Content-Type", "application/json")
		fenced := "```json\n{\"severity\":\"high\",\"confidence\":0.42,\"reason\":\"A person is at the gate after hours.\"}\n```"
		payload, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": fenced}},
			},
		})
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	client := VLM{
		Endpoint: srv.URL,
		Model:    "vision-test",
		APIKey:   "secret",
		Client:   srv.Client(),
	}
	got, err := client.Assess(context.Background(), situation.Context{CameraName: "Gate", SiteName: "Dock 4"}, []byte{0xff, 0xd8})
	if err != nil {
		t.Fatal(err)
	}
	if got.Severity != "high" || got.Confidence != 0.42 {
		t.Fatalf("%+v", got)
	}
	if got.Reason != "A person is at the gate after hours." {
		t.Fatalf("reason %q", got.Reason)
	}
}

func TestVLMHTTPFailureIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	client := VLM{Endpoint: srv.URL, Model: "vision-test", Client: srv.Client()}
	if _, err := client.Assess(context.Background(), situation.Context{CameraName: "Gate"}, []byte{1}); err == nil {
		t.Fatal("model outage was treated as a rank")
	}
}
