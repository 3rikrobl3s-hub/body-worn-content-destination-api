package twelvelabs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSkipWhenNotConfigured(t *testing.T) {
	c := New("", "", "")
	if c.Configured() {
		t.Fatal("empty key must not be configured")
	}
	out, err := c.IndexAndAnalyze(context.Background(), "http://example/clip.mp4", "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Skipped || out.SkipReason != SkipNotConfigured {
		t.Fatalf("%+v", out)
	}
}

func TestSkipClient(t *testing.T) {
	out, err := SkipClient{}.IndexAndAnalyze(context.Background(), "", "")
	if err != nil || !out.Skipped {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestHTTPClientUsesDocumentedEndpoints(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/indexes":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": "idx1"})
		case r.Method == http.MethodPost && r.URL.Path == "/assets":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": "asset1"})
		case r.Method == http.MethodGet && r.URL.Path == "/assets/asset1":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
		case r.Method == http.MethodPost && r.URL.Path == "/indexes/idx1/indexed-assets":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": "indexed1"})
		case r.Method == http.MethodGet && r.URL.Path == "/indexes/idx1/indexed-assets/indexed1":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
		case r.Method == http.MethodPost && r.URL.Path == "/analyze/tasks":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"task_id": "task1", "status": "pending"})
		case r.Method == http.MethodGet && r.URL.Path == "/analyze/tasks/task1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ready",
				"result": map[string]string{"data": "a short summary"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New("test-key", srv.URL, "")
	c.PollEvery = 1
	out, err := c.IndexAndAnalyze(context.Background(), "http://example/clip.mp4", "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if out.AssetID != "asset1" || out.IndexedAssetID != "indexed1" || out.Summary != "a short summary" {
		t.Fatalf("%+v", out)
	}
	want := []string{
		"POST /indexes",
		"POST /assets",
		"GET /assets/asset1",
		"POST /indexes/idx1/indexed-assets",
		"GET /indexes/idx1/indexed-assets/indexed1",
		"POST /analyze/tasks",
		"GET /analyze/tasks/task1",
	}
	if len(paths) != len(want) {
		t.Fatalf("paths %v", paths)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("step %d: %s want %s", i, paths[i], want[i])
		}
	}
}
