package server

import (
	"encoding/json"
	"net/http"
	"time"
)

const (
	HealthEndpoint    = "/health"
	LivenessEndpoint  = "/health/live"
	ReadinessEndpoint = "/health/ready"
)

type healthResponse struct {
	Status    string `json:"status"`
	Live      bool   `json:"live"`
	Ready     bool   `json:"ready"`
	Storage   string `json:"storage,omitempty"`
	Queue     int    `json:"queue_pending,omitempty"`
	CheckedAt string `json:"checked_at"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	s.ensureDeps()
	resp := healthResponse{
		Live:      true,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.storageHealth(); err != nil {
		resp.Status = "unavailable"
		resp.Ready = false
		resp.Storage = err.Error()
		writeHealth(w, http.StatusServiceUnavailable, resp)
		return
	}
	resp.Status = "ok"
	resp.Ready = true
	resp.Storage = "ok"
	if s.queue != nil {
		resp.Queue = s.queue.PendingCount()
	}
	writeHealth(w, http.StatusOK, resp)
}

func (s *Server) handleLiveness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	writeHealth(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Live:      true,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	s.ensureDeps()
	if err := s.storageHealth(); err != nil {
		writeHealth(w, http.StatusServiceUnavailable, healthResponse{
			Status:    "unavailable",
			Live:      true,
			Ready:     false,
			Storage:   err.Error(),
			CheckedAt: time.Now().UTC().Format(time.RFC3339),
		})
		return
	}
	writeHealth(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Live:      true,
		Ready:     true,
		Storage:   "ok",
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) storageHealth() error {
	if s.storage == nil {
		return ErrNotFound
	}
	return s.storage.HealthCheck()
}

func writeHealth(w http.ResponseWriter, code int, resp healthResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(resp)
}
