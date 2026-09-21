package triage

import (
	"context"
	"errors"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/axis"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/oa"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

// Agent runs a fixed plan for every detection:
// publish unranked, fetch a short clip, load the situation, ask the ranker,
// then apply the confidence policy.
// The plan has no step that hides, deletes, or downgrades an alert.
type Agent struct {
	Store        *Store
	Sched        *uplink.Scheduler
	Reasoner     Reasoner
	Pull         ClipSource
	Sim          ClipSource
	PushGrace    time.Duration
	ReasonerName string
}

func NewAgent(st *Store, sched *uplink.Scheduler, reasoner Reasoner) *Agent {
	name := "vlm"
	switch reasoner.(type) {
	case DemoReasoner:
		name = "demo"
	case UnavailableReasoner:
		name = "off"
	case nil:
		name = "off"
		reasoner = UnavailableReasoner{}
	}
	return &Agent{
		Store:        st,
		Sched:        sched,
		Reasoner:     reasoner,
		Pull:         PullSource{},
		Sim:          SimClip{},
		PushGrace:    2 * time.Second,
		ReasonerName: name,
	}
}

// Ingest publishes the alert before ranking starts.
func (a *Agent) Ingest(ctx context.Context, tenantID string, p oa.Primitive) (Alert, error) {
	alert, err := a.Store.CreateFromPrimitive(tenantID, p)
	if err != nil {
		return Alert{}, err
	}
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		a.Run(c, alert.ID)
	}()
	return alert, nil
}

// IngestSync publishes and ranks before returning. Seed and tests use it.
func (a *Agent) IngestSync(ctx context.Context, tenantID string, p oa.Primitive) (Alert, error) {
	alert, err := a.Store.CreateFromPrimitive(tenantID, p)
	if err != nil {
		return Alert{}, err
	}
	a.Run(ctx, alert.ID)
	got, ok := a.Store.Alert(alert.ID)
	if !ok {
		return Alert{}, errors.New("alert disappeared")
	}
	return got, nil
}

// Run ranks an alert that is already visible. Failure leaves it unranked.
func (a *Agent) Run(ctx context.Context, id string) {
	alert, ok := a.Store.Alert(id)
	if !ok {
		return
	}
	clip, sit, err := a.gather(ctx, alert)
	if err != nil {
		a.Store.MarkFailed(id, "Reasoning unavailable: the short clip was not retrieved. The event is unranked.")
		return
	}
	reasoner := a.Reasoner
	if reasoner == nil {
		reasoner = UnavailableReasoner{}
	}
	assessment, err := reasoner.Assess(ctx, sit, clip.Body)
	if err != nil {
		a.Store.MarkFailed(id, "Reasoning unavailable: the vision ranker failed. The event is unranked.")
		return
	}
	decision, err := rank.Decide(rank.Proposal{
		Severity:   assessment.Severity,
		Confidence: assessment.Confidence,
		Reason:     assessment.Reason,
	})
	if err != nil {
		a.Store.MarkFailed(id, "Reasoning unavailable: the vision ranker did not return a usable assessment. The event is unranked.")
		return
	}
	a.Store.MarkRanked(id, decision, sit, clip, a.ReasonerName)
}

func (a *Agent) gather(ctx context.Context, alert Alert) (Clip, situation.Context, error) {
	cam, ok := a.Store.Camera(alert.CameraID)
	if !ok || alert.CameraID == "" {
		return Clip{}, situation.Context{}, errors.New("no camera")
	}
	var (
		clip Clip
		err  error
	)
	switch cam.ClipMode {
	case ClipPush:
		clip, err = a.waitPush(ctx, cam.Serial, alert.OccurredAt)
	case ClipPull:
		if a.Sched == nil {
			return Clip{}, situation.Context{}, errors.New("no uplink scheduler")
		}
		rel, aerr := a.Sched.AcquireClip(ctx, cam.UplinkID)
		if aerr != nil {
			return Clip{}, situation.Context{}, aerr
		}
		clip, err = a.pull().Fetch(ctx, cam, alert.OccurredAt)
		rel()
	default:
		clip, err = a.sim().Fetch(ctx, cam, alert.OccurredAt)
	}
	if err != nil {
		return Clip{}, situation.Context{}, err
	}
	if clip.End.Sub(clip.Start) <= 0 || clip.End.Sub(clip.Start) > axis.MaxExport {
		return Clip{}, situation.Context{}, errors.New("clip window is not bounded")
	}
	a.Store.mu.Lock()
	sit := situation.Assemble(a.Store.situationInput(alert, cam))
	a.Store.mu.Unlock()
	return clip, sit, nil
}

func (a *Agent) waitPush(ctx context.Context, serial string, at time.Time) (Clip, error) {
	grace := a.PushGrace
	if grace <= 0 {
		grace = 2 * time.Second
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if body, ok := a.Store.takePushClip(serial, at); ok {
			start, end := axis.Window(at)
			return Clip{
				Body:        body,
				ContentType: "image/jpeg",
				Start:       start,
				End:         end,
				Source:      "push",
			}, nil
		}
		select {
		case <-ctx.Done():
			return Clip{}, ctx.Err()
		case <-deadline.C:
			return Clip{}, errors.New("camera did not push a clip")
		case <-tick.C:
		}
	}
}

func (a *Agent) pull() ClipSource {
	if a.Pull != nil {
		return a.Pull
	}
	return PullSource{}
}

func (a *Agent) sim() ClipSource {
	if a.Sim != nil {
		return a.Sim
	}
	return SimClip{}
}
