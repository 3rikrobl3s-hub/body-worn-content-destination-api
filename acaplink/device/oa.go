package device

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
)

// OAHandler accepts Object Analytics posts from an action rule on the camera.
func OAHandler(handle func(camera.OAEvent) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ev, err := DecodeOA(body, time.Now().UTC())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := handle(ev); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

type localOA struct {
	Class      string `json:"class"`
	Zone       string `json:"zone"`
	Active     *bool  `json:"active"`
	OccurredAt string `json:"occurredAt"`
}

// DecodeOA accepts either a small local body or an Object Analytics JSON event.
func DecodeOA(body []byte, now time.Time) (camera.OAEvent, error) {
	var local localOA
	if err := json.Unmarshal(body, &local); err != nil {
		return camera.OAEvent{}, err
	}
	if strings.TrimSpace(local.Class) != "" {
		at := now
		if local.OccurredAt != "" {
			parsed, err := time.Parse(time.RFC3339, local.OccurredAt)
			if err != nil {
				return camera.OAEvent{}, err
			}
			at = parsed
		}
		active := true
		if local.Active != nil {
			active = *local.Active
		}
		return camera.OAEvent{Class: local.Class, Zone: local.Zone, Active: active, At: at}, nil
	}
	prim, err := oa.Parse(body)
	if err != nil {
		return camera.OAEvent{}, err
	}
	class := prim.ObjectClass
	if class == "" {
		class = prim.ScenarioType
	}
	zone := prim.Scenario
	return camera.OAEvent{Class: class, Zone: zone, Active: prim.Active, At: prim.OccurredAt}, nil
}
