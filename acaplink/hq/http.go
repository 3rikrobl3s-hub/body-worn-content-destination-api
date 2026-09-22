package hq

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

// Handler is the lab HTTP binding of the same messages MQTT would carry.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/publish", s.handlePublish)
	mux.HandleFunc("POST /v1/tickets", s.handleTicket)
	mux.HandleFunc("PUT /v1/blobs/{token}", s.handleBlob)
	mux.HandleFunc("GET /v1/alerts", s.handleAlerts)
	mux.HandleFunc("GET /v1/cameras", s.handleCameras)
	mux.HandleFunc("POST /v1/desired", s.handleDesired)
	mux.HandleFunc("GET /v1/desired", s.handleGetDesired)
	mux.HandleFunc("POST /v1/ack", s.handleAck)
	return mux
}

func (s *Service) handlePublish(w http.ResponseWriter, r *http.Request) {
	id, err := cameraID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Topic string          `json:"topic"`
		Body  json.RawMessage `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, ErrBadMessage)
		return
	}
	if err := s.Accept(id, in.Topic, in.Body); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleTicket(w http.ResponseWriter, r *http.Request) {
	id, err := cameraID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		LocalAlertID string `json:"localAlertId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, ErrBadMessage)
		return
	}
	tk, err := s.IssueTicket(id, in.LocalAlertID, protocol.TicketTTL)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, tk)
}

func (s *Service) handleBlob(w http.ResponseWriter, r *http.Request) {
	id, err := cameraID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeErr(w, ErrBadMessage)
		return
	}
	token := r.PathValue("token")
	if err := s.SaveBlob(id, token, r.URL.Query().Get("alert"), body); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleAlerts(w http.ResponseWriter, r *http.Request) {
	admin := bearerAdmin(r)
	rows := s.Alerts(r.URL.Query().Get("tenant"))
	if !admin {
		id, err := cameraID(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		filtered := rows[:0]
		for _, row := range rows {
			if row.TenantID == id.TenantID && row.SiteID == id.SiteID && row.CameraID == id.CameraID {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Service) handleCameras(w http.ResponseWriter, r *http.Request) {
	if !bearerAdmin(r) {
		writeErr(w, ErrUnauthorized)
		return
	}
	s.mu.Lock()
	out := make([]Camera, 0, len(s.cameras))
	tenant := r.URL.Query().Get("tenant")
	for _, cam := range s.cameras {
		if tenant == "" || cam.TenantID == tenant {
			out = append(out, cam)
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleDesired(w http.ResponseWriter, r *http.Request) {
	if !bearerAdmin(r) {
		writeErr(w, ErrUnauthorized)
		return
	}
	var in struct {
		TenantID string                `json:"tenantId"`
		SiteID   string                `json:"siteId"`
		CameraID string                `json:"cameraId"`
		State    protocol.DesiredState `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, ErrBadMessage)
		return
	}
	id := protocol.Identity{TenantID: in.TenantID, SiteID: in.SiteID, CameraID: in.CameraID}
	if !id.Valid() {
		writeErr(w, ErrBadMessage)
		return
	}
	s.SetDesired(id, in.State)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleGetDesired(w http.ResponseWriter, r *http.Request) {
	id, err := cameraID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.Desired(id))
}

func (s *Service) handleAck(w http.ResponseWriter, r *http.Request) {
	if !bearerAdmin(r) {
		writeErr(w, ErrUnauthorized)
		return
	}
	var in struct {
		TenantID     string `json:"tenantId"`
		SiteID       string `json:"siteId"`
		CameraID     string `json:"cameraId"`
		LocalAlertID string `json:"localAlertId"`
		State        string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, ErrBadMessage)
		return
	}
	id := protocol.Identity{TenantID: in.TenantID, SiteID: in.SiteID, CameraID: in.CameraID}
	if !id.Valid() || in.LocalAlertID == "" {
		writeErr(w, ErrBadMessage)
		return
	}
	s.RecordAck(OperatorAck{
		Identity:     id,
		LocalAlertID: in.LocalAlertID,
		State:        in.State,
		At:           s.Now(),
	})
	w.WriteHeader(http.StatusNoContent)
}

func cameraID(r *http.Request) (protocol.Identity, error) {
	cn := r.Header.Get("X-Client-CN")
	if cn == "" {
		return protocol.Identity{}, ErrUnauthorized
	}
	return protocol.ParseCN(cn)
}

func bearerAdmin(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	return h == "Bearer "+DevAdmin || strings.TrimPrefix(h, "Bearer ") == DevAdmin && strings.HasPrefix(h, "Bearer ")
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnauthorized):
		http.Error(w, err.Error(), http.StatusUnauthorized)
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrTicket):
		http.Error(w, err.Error(), http.StatusForbidden)
	default:
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
