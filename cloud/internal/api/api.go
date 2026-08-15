package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/ingest"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/store"
)

type Server struct {
	Store       store.Store
	APIToken    string
	IngestToken string
	MaxAttempts int
	Now         func() time.Time
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /health/live", s.live)
	mux.HandleFunc("GET /health/ready", s.ready)

	mux.HandleFunc("POST /v1/tenants", s.createTenant)
	mux.HandleFunc("GET /v1/tenants/{tenantID}", s.getTenant)

	mux.HandleFunc("POST /v1/tenants/{tenantID}/sites", s.createSite)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/sites", s.listSites)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/sites/{id}", s.getSite)

	mux.HandleFunc("POST /v1/tenants/{tenantID}/devices", s.createDevice)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/devices", s.listDevices)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/devices/{id}", s.getDevice)

	mux.HandleFunc("POST /v1/ingest/complete-recording", s.completeRecording)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/recordings", s.listRecordings)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/recordings/{id}", s.getRecording)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/jobs", s.listJobs)
	mux.HandleFunc("GET /v1/tenants/{tenantID}/jobs/{id}", s.getJob)

	return withRequestID(mux)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "checked_at": s.now().Format(time.RFC3339)})
}

func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "live": true})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if s.Store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "ready": true})
}

type createTenantReq struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	var req createTenantReq
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Slug = store.NormalizeSlug(req.Slug)
	if req.Slug == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "slug and name are required")
		return
	}
	t, err := s.Store.CreateTenant(r.Context(), model.Tenant{Slug: req.Slug, Name: req.Name})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) getTenant(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	id, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	t, err := s.Store.GetTenant(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

type createSiteReq struct {
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	var req createSiteReq
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ExternalID == "" {
		writeError(w, http.StatusBadRequest, "external_id is required")
		return
	}
	if req.Name == "" {
		req.Name = req.ExternalID
	}
	site, err := s.Store.CreateSite(r.Context(), model.Site{TenantID: tenantID, ExternalID: req.ExternalID, Name: req.Name})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, site)
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	sites, err := s.Store.ListSites(r.Context(), tenantID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sites})
}

func (s *Server) getSite(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	id, ok := parseID(w, r.PathValue("id"))
	if !ok {
		return
	}
	site, err := s.Store.GetSite(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, site)
}

type createDeviceReq struct {
	SerialNumber string `json:"serial_number"`
	Name         string `json:"name"`
	Model        string `json:"model"`
	SiteID       string `json:"site_id"`
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	var req createDeviceReq
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.SerialNumber == "" {
		writeError(w, http.StatusBadRequest, "serial_number is required")
		return
	}
	d := model.Device{TenantID: tenantID, SerialNumber: req.SerialNumber, Name: req.Name, Model: req.Model}
	if req.SiteID != "" {
		id, err := uuid.Parse(req.SiteID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "site_id must be a UUID")
			return
		}
		d.SiteID = &id
	}
	out, err := s.Store.CreateDevice(r.Context(), d)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	items, err := s.Store.ListDevices(r.Context(), tenantID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	id, ok := parseID(w, r.PathValue("id"))
	if !ok {
		return
	}
	d, err := s.Store.GetDevice(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) completeRecording(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.ingestToken()) {
		return
	}
	var ev ingest.CompleteRecordingEvent
	if err := decode(r, &ev); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ev.TenantID == "" {
		ev.TenantID = r.Header.Get("X-Tenant-ID")
	}
	if err := ev.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, job, created, err := s.accept(r.Context(), ev)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{
		"created":   created,
		"recording": rec,
		"job":       job,
	})
}

func (s *Server) accept(ctx context.Context, ev ingest.CompleteRecordingEvent) (model.Recording, model.IngestJob, bool, error) {
	tenantID := ev.TenantUUID()
	if _, err := s.Store.GetTenant(ctx, tenantID); err != nil {
		return model.Recording{}, model.IngestJob{}, false, err
	}
	var siteID, deviceID *uuid.UUID
	if ext := ev.SiteExternalID(); ext != "" {
		site, err := s.Store.UpsertSite(ctx, tenantID, ext, ext)
		if err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
		siteID = &site.ID
	}
	if serial := ev.DeviceSerial(); serial != "" {
		dev, err := s.Store.UpsertDevice(ctx, tenantID, siteID, serial, "", ev.Metadata["bwc_model"])
		if err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
		deviceID = &dev.ID
	}
	rec := model.Recording{
		TenantID:      tenantID,
		SiteID:        siteID,
		DeviceID:      deviceID,
		ContainerID:   ev.ContainerID,
		Status:        model.RecordingPending,
		ContainerType: ev.ContainerType(),
	}
	objects := make([]model.RecordingObject, 0, len(ev.Objects))
	for _, o := range ev.NormalizedObjects() {
		objects = append(objects, model.RecordingObject{
			ID:        uuid.New(),
			TenantID:  tenantID,
			ObjectKey: o.Key,
			Checksum:  o.Checksum,
			SizeBytes: o.Size,
			Kind:      o.Kind,
		})
	}
	return s.Store.AcceptCompleteRecording(ctx, rec, objects, s.maxAttempts())
}

func (s *Server) listRecordings(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	items, err := s.Store.ListRecordings(r.Context(), tenantID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getRecording(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	id, ok := parseID(w, r.PathValue("id"))
	if !ok {
		return
	}
	rec, err := s.Store.GetRecording(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	objects, err := s.Store.ListRecordingObjects(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	ext, err := s.Store.ListExternalIDs(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": rec, "objects": objects, "external_ids": ext})
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	items, err := s.Store.ListJobs(r.Context(), tenantID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, s.APIToken) {
		return
	}
	tenantID, ok := parseID(w, r.PathValue("tenantID"))
	if !ok {
		return
	}
	id, ok := parseID(w, r.PathValue("id"))
	if !ok {
		return
	}
	job, err := s.Store.GetJob(r.Context(), tenantID, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request, token string) bool {
	if token == "" {
		writeError(w, http.StatusUnauthorized, "server token is not configured")
		return false
	}
	got := bearerToken(r)
	if got == "" {
		got = r.Header.Get("X-API-Token")
	}
	if got != token {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (s *Server) ingestToken() string {
	if s.IngestToken != "" {
		return s.IngestToken
	}
	return s.APIToken
}

func (s *Server) maxAttempts() int {
	if s.MaxAttempts > 0 {
		return s.MaxAttempts
	}
	return 8
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func decode(r *http.Request, dest any) error {
	return json.NewDecoder(r.Body).Decode(dest)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func parseID(w http.ResponseWriter, raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return uuid.Nil, false
	}
	return id, true
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrTenantMissing):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("store error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type contextKey string

const requestIDKey contextKey = "request_id"

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}
