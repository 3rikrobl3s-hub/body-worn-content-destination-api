package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealthEndpoints(t *testing.T) {
	storageLocation, cleanUp := getStorageLocation(t)
	defer cleanUp()
	s := &Server{
		settings: &Settings{StorageLocation: storageLocation, TokenSecret: tokenSecret},
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	for _, path := range []string{"/health", "/health/live", "/health/ready"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d body %s", path, resp.StatusCode, body)
		}
		if resp.Header.Get("X-Request-Id") == "" {
			t.Fatalf("%s missing request id", path)
		}
		var parsed healthResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatal(err)
		}
		if !parsed.Live {
			t.Fatalf("%s not live", path)
		}
	}
}

func TestReadinessFailsWhenStorageMissing(t *testing.T) {
	s := &Server{
		settings: &Settings{StorageLocation: "/no/such/storage/dir", TokenSecret: tokenSecret},
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestHealthDoesNotRequireAuth(t *testing.T) {
	storageLocation, cleanUp := getStorageLocation(t)
	defer cleanUp()
	s := &Server{
		settings: &Settings{StorageLocation: storageLocation, TokenSecret: tokenSecret},
	}
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("got %d", rr.Code)
	}
}

func TestGracefulShutdown(t *testing.T) {
	storageLocation, cleanUp := getStorageLocation(t)
	defer cleanUp()
	s := &Server{
		settings: &Settings{StorageLocation: storageLocation, TokenSecret: tokenSecret},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := s.newHTTPServer(ln.Addr().String(), s.Handler())
	s.httpServers = []*http.Server{srv}
	go srv.Serve(ln)

	resp, err := http.Get("http://" + ln.Addr().String() + "/health/live")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = http.Get("http://" + ln.Addr().String() + "/health/live")
	if err == nil {
		t.Fatal("expected connection error after shutdown")
	}
}
