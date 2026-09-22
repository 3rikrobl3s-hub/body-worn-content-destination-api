package uplink

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestPlannedBudgetLeavesHeadroomOnCellular(t *testing.T) {
	live, clip := PlannedBudget(20000)
	if live+clip != 14000 {
		t.Fatalf("planned total = %d, want 14000 (70%% of 20 Mbps)", live+clip)
	}
	if clip != 3500 || live != 10500 {
		t.Fatalf("live %d clip %d", live, clip)
	}
}

func TestPointToPointAdmitsEightyLowResTiles(t *testing.T) {
	s := New()
	s.Register(Link{ID: "p2p", Medium: PointToPoint, CapacityKbps: 100000})
	for i := 0; i < 80; i++ {
		v, err := s.Watch("p2p", fmt.Sprintf("c%d", i), "op", LowRes)
		if err != nil {
			t.Fatal(err)
		}
		if v.Profile != LowRes {
			t.Fatalf("tile %d profile %s note %s", i, v.Profile, v.Note)
		}
	}
	snap := s.Snapshot("p2p")
	if snap.Paused != 0 || snap.Granted != 80 {
		t.Fatalf("granted %d paused %d", snap.Granted, snap.Paused)
	}
	if snap.LiveUsedKbps != 80*LowResKbps {
		t.Fatalf("used %d", snap.LiveUsedKbps)
	}
}

func TestCellularPausesTilesPastTheLiveBudget(t *testing.T) {
	s := New()
	s.Register(Link{ID: "cell", Medium: Cellular, CapacityKbps: 20000})
	live, _ := PlannedBudget(20000)
	want := live / LowResKbps
	const requested = 80
	for i := 0; i < requested; i++ {
		if _, err := s.Watch("cell", fmt.Sprintf("c%d", i), "op", LowRes); err != nil {
			t.Fatal(err)
		}
	}
	snap := s.Snapshot("cell")
	if snap.Granted != want {
		t.Fatalf("granted %d, budget allows %d", snap.Granted, want)
	}
	if snap.Paused != requested-want {
		t.Fatalf("paused %d", snap.Paused)
	}
	if snap.LiveUsedKbps > live {
		t.Fatalf("used %d over live budget %d", snap.LiveUsedKbps, live)
	}
	first, ok := s.Camera("c0")
	if !ok || first.Profile != LowRes {
		t.Fatalf("oldest tile %+v", first)
	}
	last, ok := s.Camera("c79")
	if !ok || last.Profile != Paused {
		t.Fatalf("newest tile should stay on the wall as paused, got %+v", last)
	}
}

func TestSecondViewerDoesNotDoubleThePull(t *testing.T) {
	s := New()
	s.Register(Link{ID: "p2p", Medium: PointToPoint, CapacityKbps: 100000})
	if _, err := s.Watch("p2p", "cam", "op1", LowRes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Watch("p2p", "cam", "op2", LowRes); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot("p2p").LiveUsedKbps; got != LowResKbps {
		t.Fatalf("used %d, want one pull of %d", got, LowResKbps)
	}
	s.Release("cam", "op1")
	if v, ok := s.Camera("cam"); !ok || v.Profile != LowRes {
		t.Fatalf("stream dropped while a viewer remains: %+v", v)
	}
	s.Release("cam", "op2")
	if _, ok := s.Camera("cam"); ok {
		t.Fatal("grant survived the last viewer")
	}
}

func TestFullResOnDemandPreemptsLowResOnTheSameUplink(t *testing.T) {
	s := New()
	s.Register(Link{ID: "cell", Medium: Cellular, CapacityKbps: 20000})
	live, _ := PlannedBudget(20000)
	n := live / LowResKbps
	for i := 0; i < n; i++ {
		if _, err := s.Watch("cell", fmt.Sprintf("c%d", i), "op", LowRes); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.Watch("cell", "c0", "op", FullRes)
	if err != nil {
		t.Fatal(err)
	}
	if v.Profile != FullRes {
		t.Fatalf("inspect stream not admitted: %+v", v)
	}
	snap := s.Snapshot("cell")
	if snap.LiveUsedKbps > live {
		t.Fatalf("used %d over %d", snap.LiveUsedKbps, live)
	}
	if snap.Paused == 0 {
		t.Fatal("full-res did not pause low-res tiles to stay inside the uplink")
	}
}

func TestReleasingATileRestoresAPausedOne(t *testing.T) {
	s := New()
	s.Register(Link{ID: "cell", Medium: Cellular, CapacityKbps: 20000})
	live, _ := PlannedBudget(20000)
	n := live/LowResKbps + 1
	for i := 0; i < n; i++ {
		if _, err := s.Watch("cell", fmt.Sprintf("c%d", i), "op", LowRes); err != nil {
			t.Fatal(err)
		}
	}
	pausedID := fmt.Sprintf("c%d", n-1)
	if v, _ := s.Camera(pausedID); v.Profile != Paused {
		t.Fatalf("tail %+v", v)
	}
	s.Release("c0", "op")
	if v, ok := s.Camera(pausedID); !ok || v.Profile != LowRes {
		t.Fatalf("paused tile was not restored: %+v ok %v", v, ok)
	}
}

func TestCellularClipPullsAreSerializedInTheReserve(t *testing.T) {
	s := New()
	s.Register(Link{ID: "cell", Medium: Cellular, CapacityKbps: 20000})
	rel, err := s.AcquireClip(context.Background(), "cell")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := s.AcquireClip(ctx, "cell"); err == nil {
		t.Fatal("second clip pull was admitted on a 20 Mbps cellular reserve")
	}
	rel()
	rel, err = s.AcquireClip(context.Background(), "cell")
	if err != nil {
		t.Fatal(err)
	}
	rel()
}

func TestReleaseViewerFreesTheUplink(t *testing.T) {
	s := New()
	s.Register(Link{ID: "cell", Medium: Cellular, CapacityKbps: 20000})
	if _, err := s.Watch("cell", "cam-a", "leaving", LowRes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Watch("cell", "cam-a", "staying", LowRes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Watch("cell", "cam-b", "leaving", LowRes); err != nil {
		t.Fatal(err)
	}
	s.ReleaseViewer("leaving")
	if _, ok := s.Camera("cam-b"); ok {
		t.Fatal("camera stayed granted after its only viewer signed out")
	}
	v, ok := s.Camera("cam-a")
	if !ok || v.Profile != LowRes || v.Kbps != LowResKbps {
		t.Fatalf("shared camera was dropped or doubled: %+v ok %v", v, ok)
	}
	if got := s.Snapshot("cell").LiveUsedKbps; got != LowResKbps {
		t.Fatalf("used %d after sign-out", got)
	}
}

func TestPointToPointAllowsThreeClipPulls(t *testing.T) {
	s := New()
	s.Register(Link{ID: "p2p", Medium: PointToPoint, CapacityKbps: 100000})
	var rels []func()
	for i := 0; i < 3; i++ {
		rel, err := s.AcquireClip(context.Background(), "p2p")
		if err != nil {
			t.Fatal(err)
		}
		rels = append(rels, rel)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := s.AcquireClip(ctx, "p2p"); err == nil {
		t.Fatal("fourth clip exceeded the point-to-point cap")
	}
	for _, rel := range rels {
		rel()
	}
}
