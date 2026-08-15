package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/store"
)

func TestIngestCompleteRecordingCreatesJob(t *testing.T) {
	mem := store.NewMemory()
	tenant, err := mem.CreateTenant(context.Background(), model.Tenant{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: mem, APIToken: "api", IngestToken: "ingest", MaxAttempts: 4}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	body := map[string]any{
		"event":        "recording.complete",
		"tenant_id":    tenant.TenantID.String(),
		"site":         "Downtown",
		"device":       "W800SERIAL",
		"container_id": "user_W800SERIAL_20240101T120000Z",
		"objects": []map[string]any{
			{"key": "tenants/" + tenant.TenantID.String() + "/user_W800SERIAL_20240101T120000Z/clip.mkv", "checksum": "deadbeef", "size_bytes": 12, "kind": "clip"},
			{"key": "tenants/" + tenant.TenantID.String() + "/user_W800SERIAL_20240101T120000Z/complete", "kind": "complete"},
		},
	}
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/ingest/complete-recording", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer ingest")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var out struct {
		Created   bool             `json:"created"`
		Recording model.Recording  `json:"recording"`
		Job       model.IngestJob  `json:"job"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !out.Created || out.Job.ID.String() == "" || out.Job.Status != model.JobPending {
		t.Fatalf("%+v", out)
	}
	if len(out.Job.Steps) != len(model.Pipeline) {
		t.Fatalf("steps %d", len(out.Job.Steps))
	}

	// Duplicate complete event is idempotent and does not start a second job.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/ingest/complete-recording", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer ingest")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var out2 struct {
		Created bool            `json:"created"`
		Job     model.IngestJob `json:"job"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&out2)
	if out2.Created || out2.Job.ID != out.Job.ID {
		t.Fatalf("idempotent %+v", out2)
	}

	list, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/tenants/"+tenant.TenantID.String()+"/jobs", nil)
	if err != nil {
		t.Fatal(err)
	}
	list.Header.Set("Authorization", "Bearer api")
	lr, err := http.DefaultClient.Do(list)
	if err != nil {
		t.Fatal(err)
	}
	defer lr.Body.Close()
	if lr.StatusCode != http.StatusOK {
		t.Fatalf("list jobs %d", lr.StatusCode)
	}
	var listed struct {
		Items []model.IngestJob `json:"items"`
	}
	_ = json.NewDecoder(lr.Body).Decode(&listed)
	if len(listed.Items) != 1 {
		t.Fatalf("want 1 job, got %d", len(listed.Items))
	}
}

func TestIngestRejectsUnauthorizedAndBadPayload(t *testing.T) {
	mem := store.NewMemory()
	s := &Server{Store: mem, APIToken: "api", IngestToken: "ingest"}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/ingest/complete-recording", bytes.NewReader([]byte(`{}`)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/ingest/complete-recording", bytes.NewReader([]byte(`{"tenant_id":"x"}`)))
	req.Header.Set("Authorization", "Bearer ingest")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad payload %d", resp.StatusCode)
	}
}

func TestCreateTenantSiteDevice(t *testing.T) {
	mem := store.NewMemory()
	s := &Server{Store: mem, APIToken: "api"}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/tenants", bytes.NewReader([]byte(`{"slug":"acme","name":"Acme"}`)))
	req.Header.Set("Authorization", "Bearer api")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("tenant %d", resp.StatusCode)
	}
	var tenant model.Tenant
	_ = json.NewDecoder(resp.Body).Decode(&tenant)

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/tenants/"+tenant.TenantID.String()+"/sites", bytes.NewReader([]byte(`{"external_id":"downtown","name":"Downtown"}`)))
	req.Header.Set("Authorization", "Bearer api")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("site %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/tenants/"+tenant.TenantID.String()+"/devices", bytes.NewReader([]byte(`{"serial_number":"W800SERIAL","name":"Unit 1"}`)))
	req.Header.Set("Authorization", "Bearer api")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("device %d", resp.StatusCode)
	}
}

func TestHealthUnauthenticated(t *testing.T) {
	s := &Server{Store: store.NewMemory()}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d", resp.StatusCode)
	}
}
