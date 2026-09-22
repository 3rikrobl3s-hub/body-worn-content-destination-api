package api

import (
	"io"
	"net/http"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
)

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.Store.TenantByIngestToken(bearer(r))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad event", http.StatusBadRequest)
		return
	}
	prim, err := oa.Parse(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !prim.Active {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"accepted":     true,
			"alertCreated": false,
			"note":         "inactive object analytics edge; not an alert",
		})
		return
	}
	alert, err := s.Agent.Ingest(r.Context(), tenantID, prim)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusAccepted, toAlert(alert))
}

func (s *Server) ingestClip(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.Store.TenantByIngestToken(bearer(r))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	serial := r.Header.Get("X-Camera-Serial")
	if serial == "" {
		http.Error(w, "missing camera serial", http.StatusBadRequest)
		return
	}
	if !s.serialInTenant(tenantID, serial) {
		http.Error(w, "unknown camera", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil || len(body) == 0 {
		http.Error(w, "empty clip", http.StatusBadRequest)
		return
	}
	at := time.Now().UTC()
	if raw := r.Header.Get("X-Occurred-At"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			http.Error(w, "bad timestamp", http.StatusBadRequest)
			return
		}
		at = parsed
	}
	s.Store.PutPushClip(serial, at, body)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}

func (s *Server) serialInTenant(tenantID, serial string) bool {
	for _, cam := range s.Store.Cameras([]string{tenantID}) {
		if cam.Serial == serial {
			return true
		}
	}
	return false
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	includeClosed := r.URL.Query().Get("scope") == "all"
	alerts := s.Store.Alerts(s.tenantIDs(d), includeClosed)
	out := make([]alertDTO, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, toAlert(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	alert, ok := s.Store.Alert(r.PathValue("id"))
	if !ok || !s.canSee(d, alert.TenantID) {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, toAlert(alert))
}

func (s *Server) disposition(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	current, ok := s.Store.Alert(r.PathValue("id"))
	if !ok || !s.canSee(d, current.TenantID) {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Action string `json:"action"`
		Note   string `json:"note"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad disposition", http.StatusBadRequest)
		return
	}
	updated, err := s.Store.SetDisposition(current.ID, d.Name, req.Action, req.Note, time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, toAlert(updated))
}

func (s *Server) demoEvent(w http.ResponseWriter, r *http.Request) {
	if !s.Demo {
		http.NotFound(w, r)
		return
	}
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	var req struct {
		Serial       string `json:"serial"`
		ObjectClass  string `json:"objectClass"`
		Scenario     string `json:"scenario"`
		ScenarioType string `json:"scenarioType"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad event", http.StatusBadRequest)
		return
	}
	var cam *triage.Camera
	for _, c := range s.Store.Cameras(s.tenantIDs(d)) {
		if c.Serial == req.Serial {
			copy := c
			cam = &copy
			break
		}
	}
	if cam == nil {
		http.NotFound(w, r)
		return
	}
	if req.ObjectClass == "" {
		req.ObjectClass = "human"
	}
	if req.Scenario == "" {
		req.Scenario = "manual"
	}
	if req.ScenarioType == "" {
		req.ScenarioType = "objectInArea"
	}
	alert, err := s.Agent.Ingest(r.Context(), cam.TenantID, oa.Primitive{
		Serial:       cam.Serial,
		OccurredAt:   time.Now().UTC(),
		Scenario:     req.Scenario,
		ScenarioType: req.ScenarioType,
		ObjectClass:  req.ObjectClass,
		Active:       true,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusAccepted, toAlert(alert))
}
