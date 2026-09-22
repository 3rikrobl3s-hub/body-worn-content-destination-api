package api

import (
	"net/http"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/media"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	cam, ok := s.Store.Camera(r.PathValue("cameraId"))
	if !ok || !s.canSee(d, cam.TenantID) {
		http.NotFound(w, r)
		return
	}
	profile := uplink.Paused
	if s.Sched != nil {
		if view, watching := s.Sched.Camera(cam.ID); watching {
			profile = view.Profile
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Watchfloor-Profile", profile)
	if profile == uplink.Paused || profile == "" {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(media.JPEG(cam.Name, 2, 0, false))
		return
	}
	// One JPEG per request. The browser refreshes tiles; the uplink grant stays
	// one shared pull no matter how many dispatchers are looking.
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Watchfloor-Source", cam.ClipMode)
	_, _ = w.Write(media.JPEG(cam.Name, len(cam.Serial), int(time.Now().Unix()), profile == uplink.FullRes))
}

func (s *Server) clip(w http.ResponseWriter, r *http.Request) {
	d, ok := s.requireDispatcher(w, r)
	if !ok {
		return
	}
	alert, ok := s.Store.Clip(r.PathValue("alertId"))
	if !ok || !s.canSee(d, alert.TenantID) {
		http.NotFound(w, r)
		return
	}
	ctype := alert.ClipContentType
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Header().Set("X-Watchfloor-Evidence", "working-copy")
	_, _ = w.Write(alert.Clip)
}
