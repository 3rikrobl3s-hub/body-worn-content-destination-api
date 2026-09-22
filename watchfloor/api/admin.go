package api

import (
	"net/http"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
)

func (s *Server) adminTenants(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad tenant", http.StatusBadRequest)
		return
	}
	tenant, err := s.Store.CreateTenant(req.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": tenant.ID, "name": tenant.Name})
}

func (s *Server) adminSites(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		TenantID     string `json:"tenantId"`
		Name         string `json:"name"`
		Timezone     string `json:"timezone"`
		Kind         string `json:"kind"`
		Medium       string `json:"medium"`
		CapacityKbps int    `json:"capacityKbps"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	site, err := s.Store.CreateSite(triage.NewSite{
		TenantID:     req.TenantID,
		Name:         req.Name,
		Timezone:     req.Timezone,
		Kind:         req.Kind,
		Medium:       req.Medium,
		CapacityKbps: req.CapacityKbps,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.Sched != nil {
		s.Sched.Register(site.Uplink)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": site.ID, "name": site.Name})
}

func (s *Server) adminCameras(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		SiteID      string `json:"siteId"`
		Name        string `json:"name"`
		Serial      string `json:"serial"`
		Host        string `json:"host"`
		ClipMode    string `json:"clipMode"`
		DefaultWall bool   `json:"defaultWall"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad camera", http.StatusBadRequest)
		return
	}
	cam, err := s.Store.CreateCamera(triage.NewCamera{
		SiteID:      req.SiteID,
		Name:        req.Name,
		Serial:      req.Serial,
		Host:        req.Host,
		ClipMode:    req.ClipMode,
		DefaultWall: req.DefaultWall,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": cam.ID, "serial": cam.Serial})
}

func (s *Server) adminPatterns(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		SiteID  string `json:"siteId"`
		Windows []struct {
			StartMin int      `json:"startMin"`
			EndMin   int      `json:"endMin"`
			Classes  []string `json:"classes"`
			Label    string   `json:"label"`
			Weekdays []int    `json:"weekdays"`
		} `json:"windows"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad pattern", http.StatusBadRequest)
		return
	}
	pattern := situation.Pattern{}
	for _, wdw := range req.Windows {
		win := situation.Window{
			StartMin: wdw.StartMin,
			EndMin:   wdw.EndMin,
			Classes:  wdw.Classes,
			Label:    wdw.Label,
		}
		for _, day := range wdw.Weekdays {
			win.Weekdays = append(win.Weekdays, time.Weekday(day))
		}
		pattern.Windows = append(pattern.Windows, win)
	}
	if err := s.Store.SetPattern(req.SiteID, pattern); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) adminDispatchers(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		Name       string   `json:"name"`
		TenantIDs  []string `json:"tenantIds"`
		AllTenants bool     `json:"allTenants"`
		Token      string   `json:"token"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad dispatcher", http.StatusBadRequest)
		return
	}
	d, err := s.Store.CreateDispatcher(req.Name, req.TenantIDs, req.AllTenants, req.Token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": d.ID, "token": d.Token, "name": d.Name})
}

func (s *Server) adminIngestKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var req struct {
		TenantID string `json:"tenantId"`
		Token    string `json:"token"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad ingest key", http.StatusBadRequest)
		return
	}
	token, err := s.Store.CreateIngestKey(req.TenantID, req.Token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token})
}
