// Package api is the headquarters dispatch API and console.
package api

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

// Server serves the dispatch console, the alert queue, and camera ingest.
type Server struct {
	Store        *triage.Store
	Agent        *triage.Agent
	Sched        *uplink.Scheduler
	AdminToken   string
	ReasonerName string
	Demo         bool
	Deployment   string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("POST /api/v1/session", s.login)
	mux.HandleFunc("DELETE /api/v1/session", s.logout)
	mux.HandleFunc("GET /api/v1/me", s.me)
	mux.HandleFunc("POST /api/v1/ingest/object-analytics", s.ingest)
	mux.HandleFunc("POST /api/v1/ingest/clip", s.ingestClip)
	mux.HandleFunc("GET /api/v1/alerts", s.listAlerts)
	mux.HandleFunc("GET /api/v1/alerts/{id}", s.getAlert)
	mux.HandleFunc("POST /api/v1/alerts/{id}/disposition", s.disposition)
	mux.HandleFunc("GET /api/v1/cameras", s.listCameras)
	mux.HandleFunc("GET /api/v1/sites", s.listSites)
	mux.HandleFunc("POST /api/v1/wall/watch", s.watch)
	mux.HandleFunc("POST /api/v1/wall/release", s.release)
	mux.HandleFunc("GET /api/v1/wall", s.wall)
	mux.HandleFunc("GET /media/live/{cameraId}", s.live)
	mux.HandleFunc("GET /media/clips/{alertId}", s.clip)
	mux.HandleFunc("POST /api/v1/demo/events", s.demoEvent)
	mux.HandleFunc("POST /api/v1/admin/tenants", s.adminTenants)
	mux.HandleFunc("POST /api/v1/admin/sites", s.adminSites)
	mux.HandleFunc("POST /api/v1/admin/cameras", s.adminCameras)
	mux.HandleFunc("POST /api/v1/admin/patterns", s.adminPatterns)
	mux.HandleFunc("POST /api/v1/admin/dispatchers", s.adminDispatchers)
	mux.HandleFunc("POST /api/v1/admin/ingest-keys", s.adminIngestKeys)
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", noCache(http.FileServer(http.FS(sub))))
	return mux
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) deployment() string {
	if s.Deployment == "" {
		return "Watchfloor"
	}
	return s.Deployment
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ingested, ranked, failed := s.Store.Counts()
	body := map[string]any{
		"deployment": s.deployment(),
		"reasoner":   s.ReasonerName,
		"ingested":   ingested,
		"ranked":     ranked,
		"failed":     failed,
		"demo":       s.Demo,
	}
	if s.Demo {
		type row struct {
			Name       string   `json:"name"`
			Token      string   `json:"token"`
			AllTenants bool     `json:"allTenants"`
			TenantIDs  []string `json:"tenantIds"`
		}
		var rows []row
		for _, d := range s.Store.Dispatchers() {
			rows = append(rows, row{Name: d.Name, Token: d.Token, AllTenants: d.AllTenants, TenantIDs: d.TenantIDs})
		}
		body["dispatchers"] = rows
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad session request", http.StatusBadRequest)
		return
	}
	d, ok := s.Store.DispatcherByToken(strings.TrimSpace(req.Token))
	if !ok {
		http.Error(w, "unknown dispatcher", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "wf_session",
		Value:    d.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"name":       d.Name,
		"allTenants": d.AllTenants,
		"tenantIds":  d.TenantIDs,
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.dispatcher(r); ok && s.Sched != nil {
		s.Sched.ReleaseViewer(d.ID)
	}
	http.SetCookie(w, &http.Cookie{Name: "wf_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	d, ok := s.dispatcher(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":       d.Name,
		"allTenants": d.AllTenants,
		"tenantIds":  d.TenantIDs,
	})
}

func (s *Server) dispatcher(r *http.Request) (triage.Dispatcher, bool) {
	token := bearer(r)
	if token == "" {
		if c, err := r.Cookie("wf_session"); err == nil {
			token = c.Value
		}
	}
	if token == "" {
		return triage.Dispatcher{}, false
	}
	return s.Store.DispatcherByToken(token)
}

func (s *Server) requireDispatcher(w http.ResponseWriter, r *http.Request) (triage.Dispatcher, bool) {
	d, ok := s.dispatcher(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return triage.Dispatcher{}, false
	}
	return d, true
}

func (s *Server) canSee(d triage.Dispatcher, tenantID string) bool {
	if d.AllTenants {
		return true
	}
	for _, id := range d.TenantIDs {
		if id == tenantID {
			return true
		}
	}
	return false
}

func (s *Server) tenantIDs(d triage.Dispatcher) []string {
	if d.AllTenants {
		return s.Store.TenantIDs()
	}
	return d.TenantIDs
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.AdminToken == "" || bearer(r) != s.AdminToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) uplinksFor(ids []string) []uplinkDTO {
	allow := map[string]bool{}
	for _, id := range ids {
		allow[id] = true
	}
	var out []uplinkDTO
	for _, site := range s.Store.Sites() {
		if !allow[site.TenantID] || s.Sched == nil {
			continue
		}
		out = append(out, toUplink(site.Name, s.Sched.Snapshot(site.Uplink.ID)))
	}
	return out
}

func bearer(r *http.Request) string {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(h, prefix))
	}
	return ""
}

func decode(r *http.Request, dest any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(dest)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
