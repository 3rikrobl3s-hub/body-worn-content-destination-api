package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/media"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/storage"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/store"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/twelvelabs"
)

func TestWorkerPipelineSkipsTwelveLabsWhenNotConfigured(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemory()
	tenant, err := mem.CreateTenant(ctx, model.Tenant{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	key := "tenants/" + tenant.TenantID.String() + "/rec/clip.mkv"
	objects := storage.NewMemoryStore("")
	objects.Seed(key, "abc", []byte("fake-video-bytes"))

	rec := model.Recording{TenantID: tenant.TenantID, ContainerID: "user_dev_t", ContainerType: "mkv"}
	_, job, _, err := mem.AcceptCompleteRecording(ctx, rec, []model.RecordingObject{{
		ObjectKey: key, Checksum: "abc", SizeBytes: 16, Kind: model.ObjectKindClip,
	}}, 3)
	if err != nil {
		t.Fatal(err)
	}

	w := &Worker{
		Store:   mem,
		Objects: objects,
		Media: &media.Fake{Avail: true, ProbeOut: media.ProbeResult{
			DurationMS: 1500, VideoCodec: "h264", Container: "mkv", HasVideo: true,
		}},
		Twelve:    twelvelabs.SkipClient{},
		WorkerID:  "test",
		PollEvery: time.Millisecond,
		Now:       func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
	}
	if err := w.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := mem.GetJob(ctx, tenant.TenantID, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.JobSucceeded {
		t.Fatalf("status %s err=%s", got.Status, got.LastError)
	}
	byStep := map[string]model.IngestJobStep{}
	for _, st := range got.Steps {
		byStep[st.Step] = st
	}
	if byStep[model.StepVerifyObjects].Status != model.StepSucceeded {
		t.Fatalf("verify %+v", byStep[model.StepVerifyObjects])
	}
	if byStep[model.StepTwelveLabs].Status != model.StepSkipped {
		t.Fatalf("twelvelabs %+v", byStep[model.StepTwelveLabs])
	}
	if byStep[model.StepTwelveLabs].Detail != twelvelabs.SkipNotConfigured {
		t.Fatalf("skip detail %q", byStep[model.StepTwelveLabs].Detail)
	}
	if byStep[model.StepRemux].Status != model.StepSucceeded {
		t.Fatalf("remux %+v", byStep[model.StepRemux])
	}
}

func TestWorkerVerifyFailsWhenObjectMissing(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemory()
	tenant, err := mem.CreateTenant(ctx, model.Tenant{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	_, job, _, err := mem.AcceptCompleteRecording(ctx, model.Recording{TenantID: tenant.TenantID, ContainerID: "c"}, []model.RecordingObject{{
		ObjectKey: "missing.mkv", Kind: model.ObjectKindClip,
	}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	w := &Worker{
		Store:   mem,
		Objects: storage.NewMemoryStore(""),
		Media:   &media.Fake{Avail: true},
		Twelve:  twelvelabs.SkipClient{},
		Now:     func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
	}
	if err := w.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := mem.GetJob(ctx, tenant.TenantID, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.JobFailed {
		t.Fatalf("status %s", got.Status)
	}
	if got.Steps[0].Status != model.StepFailed {
		t.Fatalf("step %+v", got.Steps[0])
	}
}

func TestWorkerDoesNotStartOnEmptyQueue(t *testing.T) {
	w := &Worker{Store: store.NewMemory(), Now: time.Now}
	if err := w.ProcessOne(context.Background()); err != store.ErrNoJob {
		t.Fatalf("got %v", err)
	}
}
