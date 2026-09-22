package api

import (
	"net/http"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

func (s *Server) listCameras(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	cams := s.Store.Cameras(s.tenantIDs(d))
	out := make([]cameraDTO, 0, len(cams))
	for _, cam := range cams {
		out = append(out, s.cameraDTO(cam))
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": out})
}

func (s *Server) cameraDTO(cam triage.Camera) cameraDTO {
	siteName, tenantName := "", ""
	for _, site := range s.Store.Sites() {
		if site.ID == cam.SiteID {
			siteName = site.Name
			tenantName = site.TenantName
			break
		}
	}
	return cameraDTO{
		ID:          cam.ID,
		Name:        cam.Name,
		SiteID:      cam.SiteID,
		SiteName:    siteName,
		TenantName:  tenantName,
		Serial:      cam.Serial,
		ClipMode:    cam.ClipMode,
		DefaultWall: cam.DefaultWall,
		UplinkID:    cam.UplinkID,
	}
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"uplinks": s.uplinksFor(s.tenantIDs(d))})
}

func (s *Server) watch(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	var req struct {
		CameraIDs []string `json:"cameraIds"`
		Profile   string   `json:"profile"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad watch request", http.StatusBadRequest)
		return
	}
	if req.Profile == "" {
		req.Profile = uplink.LowRes
	}
	tiles := make([]tileDTO, 0, len(req.CameraIDs))
	for _, id := range req.CameraIDs {
		cam, ok := s.Store.Camera(id)
		if !ok || !s.canSee(d, cam.TenantID) {
			http.NotFound(w, r)
			return
		}
		if s.Sched == nil {
			http.Error(w, "no uplink scheduler", http.StatusServiceUnavailable)
			return
		}
		view, err := s.Sched.Watch(cam.UplinkID, cam.ID, d.ID, req.Profile)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dto := s.cameraDTO(cam)
		tiles = append(tiles, tileDTO{
			CameraID:   cam.ID,
			Name:       dto.Name,
			SiteName:   dto.SiteName,
			TenantName: dto.TenantName,
			Profile:    view.Profile,
			Kbps:       view.Kbps,
			Note:       view.Note,
			MediaURL:   "/media/live/" + cam.ID,
		})
	}
	writeJSON(w, http.StatusOK, watchResponse{Tiles: tiles, Uplinks: s.uplinksFor(s.tenantIDs(d))})
}

func (s *Server) release(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	var req struct {
		CameraIDs []string `json:"cameraIds"`
	}
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad release request", http.StatusBadRequest)
		return
	}
	for _, id := range req.CameraIDs {
		cam, ok := s.Store.Camera(id)
		if !ok || !s.canSee(d, cam.TenantID) {
			continue
		}
		if s.Sched != nil {
			s.Sched.Release(id, d.ID)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) wall(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	tiles := []tileDTO{}
	if s.Sched != nil {
		for _, view := range s.Sched.ViewerCameras(d.ID) {
			cam, ok := s.Store.Camera(view.CameraID)
			if !ok {
				continue
			}
			dto := s.cameraDTO(cam)
			tiles = append(tiles, tileDTO{
				CameraID:   cam.ID,
				Name:       dto.Name,
				SiteName:   dto.SiteName,
				TenantName: dto.TenantName,
				Profile:    view.Profile,
				Kbps:       view.Kbps,
				Note:       view.Note,
				MediaURL:   "/media/live/" + cam.ID,
			})
		}
	}
	writeJSON(w, http.StatusOK, watchResponse{Tiles: tiles, Uplinks: s.uplinksFor(s.tenantIDs(d))})
}
