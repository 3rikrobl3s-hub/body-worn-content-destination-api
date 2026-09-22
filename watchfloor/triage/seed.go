package triage

import (
	"context"
	"fmt"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

// SeedDemo loads a small multi-tenant floor: two client sites plus a cellular
// yard large enough to show the 60–80 tile uplink limit. It ranks four
// detections, including one that cannot retrieve a clip and stays unranked.
func SeedDemo(st *Store, sched *uplink.Scheduler) (*Agent, error) {
	if sched == nil {
		sched = uplink.New()
	}
	harbor, err := st.CreateTenant("Harbor Logistics")
	if err != nil {
		return nil, err
	}
	metro, err := st.CreateTenant("Metro Retail")
	if err != nil {
		return nil, err
	}
	dock, err := st.CreateSite(NewSite{
		TenantID:     harbor.ID,
		Name:         "Dock 4",
		Timezone:     "America/Chicago",
		Kind:         "warehouse",
		Medium:       string(uplink.Cellular),
		CapacityKbps: 20000,
	})
	if err != nil {
		return nil, err
	}
	store, err := st.CreateSite(NewSite{
		TenantID:     metro.ID,
		Name:         "Store 18",
		Timezone:     "America/New_York",
		Kind:         "retail",
		Medium:       string(uplink.PointToPoint),
		CapacityKbps: 100000,
	})
	if err != nil {
		return nil, err
	}
	prairie, err := st.CreateSite(NewSite{
		TenantID:     harbor.ID,
		Name:         "Prairie Cellular Yard",
		Timezone:     "America/Chicago",
		Kind:         "yard",
		Medium:       string(uplink.Cellular),
		CapacityKbps: 20000,
	})
	if err != nil {
		return nil, err
	}
	for _, site := range []Site{dock, store, prairie} {
		sched.Register(site.Uplink)
	}
	if err := st.SetPattern(dock.ID, situation.Pattern{Windows: []situation.Window{{
		StartMin: 6 * 60,
		EndMin:   18 * 60,
		Classes:  []string{"human", "vehicle"},
		Label:    "loading shift",
	}}}); err != nil {
		return nil, err
	}
	if err := st.SetPattern(store.ID, situation.Pattern{Windows: []situation.Window{{
		StartMin: 9 * 60,
		EndMin:   21 * 60,
		Classes:  []string{"human", "vehicle"},
		Label:    "store hours",
	}}}); err != nil {
		return nil, err
	}
	if _, err := st.CreateCamera(NewCamera{SiteID: dock.ID, Name: "Yard North", Serial: "YARD-N", ClipMode: ClipSim, DefaultWall: true}); err != nil {
		return nil, err
	}
	if _, err := st.CreateCamera(NewCamera{SiteID: dock.ID, Name: "Dock Door", Serial: "DOCK-1", ClipMode: ClipSim, DefaultWall: true}); err != nil {
		return nil, err
	}
	if _, err := st.CreateCamera(NewCamera{SiteID: store.ID, Name: "Entrance", Serial: "ENT-1", ClipMode: ClipSim, DefaultWall: true}); err != nil {
		return nil, err
	}
	if _, err := st.CreateCamera(NewCamera{SiteID: store.ID, Name: "Parking", Serial: "PARK-1", ClipMode: ClipSim, DefaultWall: true}); err != nil {
		return nil, err
	}
	if _, err := st.CreateCamera(NewCamera{SiteID: store.ID, Name: "Unreachable Pull", Serial: "PULL-DOWN", ClipMode: ClipPull, Host: "blackhole"}); err != nil {
		return nil, err
	}
	for i := 0; i < 80; i++ {
		if _, err := st.CreateCamera(NewCamera{
			SiteID:   prairie.ID,
			Name:     fmt.Sprintf("Prairie %02d", i+1),
			Serial:   fmt.Sprintf("PR-%03d", i+1),
			ClipMode: ClipSim,
		}); err != nil {
			return nil, err
		}
	}
	if _, err := st.CreateDispatcher("Floor supervisor", nil, true, "demo-supervisor"); err != nil {
		return nil, err
	}
	if _, err := st.CreateDispatcher("Harbor dispatcher", []string{harbor.ID}, false, "demo-harbor"); err != nil {
		return nil, err
	}
	if _, err := st.CreateDispatcher("Metro dispatcher", []string{metro.ID}, false, "demo-metro"); err != nil {
		return nil, err
	}
	if _, err := st.CreateIngestKey(harbor.ID, "demo-ingest-harbor"); err != nil {
		return nil, err
	}
	if _, err := st.CreateIngestKey(metro.ID, "demo-ingest-metro"); err != nil {
		return nil, err
	}

	agent := NewAgent(st, sched, DemoReasoner{})
	events := []struct {
		tenant string
		prim   oa.Primitive
	}{
		{harbor.ID, oa.Primitive{Serial: "YARD-N", OccurredAt: time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC), Scenario: "perimeter", ScenarioType: "objectInArea", ObjectClass: "human", Active: true}},
		{harbor.ID, oa.Primitive{Serial: "DOCK-1", OccurredAt: time.Date(2026, 9, 21, 7, 20, 0, 0, time.UTC), Scenario: "perimeter", ScenarioType: "objectInArea", ObjectClass: "other", Active: true}},
		{metro.ID, oa.Primitive{Serial: "PULL-DOWN", OccurredAt: time.Date(2026, 9, 21, 6, 10, 0, 0, time.UTC), Scenario: "entrance", ScenarioType: "objectInArea", ObjectClass: "human", Active: true}},
		{metro.ID, oa.Primitive{Serial: "PARK-1", OccurredAt: time.Date(2026, 9, 21, 14, 0, 0, 0, time.UTC), Scenario: "parking", ScenarioType: "objectInArea", ObjectClass: "vehicle", Active: true}},
	}
	for _, ev := range events {
		if _, err := agent.IngestSync(context.Background(), ev.tenant, ev.prim); err != nil {
			return nil, err
		}
	}
	return agent, nil
}
