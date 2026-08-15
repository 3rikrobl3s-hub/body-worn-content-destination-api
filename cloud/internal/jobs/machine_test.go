package jobs

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

func TestApplyAdvancesAndSucceeds(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	job, steps := seedJob(now)
	for i, name := range model.Pipeline {
		job.CurrentStep = name
		res := StepResult{Status: model.StepSucceeded, Detail: "ok"}
		if name == model.StepTwelveLabs {
			res = StepResult{Status: model.StepSkipped, Detail: "skipped / not configured"}
		}
		job, steps = Apply(job, steps, res, now)
		if steps[i].Status != res.Status {
			t.Fatalf("step %s status %s", name, steps[i].Status)
		}
	}
	if job.Status != model.JobSucceeded {
		t.Fatalf("job status %s", job.Status)
	}
	if job.LockedAt != nil {
		t.Fatal("lock should be cleared")
	}
}

func TestApplyFailedRetryThenExhaust(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	job, steps := seedJob(now)
	job.MaxAttempts = 2
	job.Attempts = 1
	job, steps = Apply(job, steps, StepResult{Status: model.StepFailed, Detail: "missing object"}, now)
	if job.Status != model.JobRetrying {
		t.Fatalf("status %s", job.Status)
	}
	if job.NextRetryAt == nil {
		t.Fatal("expected next_retry_at")
	}
	if steps[0].Status != model.StepFailed {
		t.Fatal("failed step must stay visible")
	}

	job.Attempts = 2
	job, _ = Apply(job, steps, StepResult{Status: model.StepFailed, Detail: "still missing"}, now)
	if job.Status != model.JobFailed {
		t.Fatalf("exhausted status %s", job.Status)
	}
}

func TestApplySkipDoesNotFailJob(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	job, steps := seedJob(now)
	job.CurrentStep = model.StepRemux
	job, steps = Apply(job, steps, StepResult{Status: model.StepSkipped, Detail: "already mp4"}, now)
	if job.Status == model.JobFailed {
		t.Fatal("skip must not fail the job")
	}
	if job.CurrentStep != model.StepThumbnail {
		t.Fatalf("current step %s", job.CurrentStep)
	}
	if steps[2].Status != model.StepSkipped {
		t.Fatalf("remux status %s", steps[2].Status)
	}
}

func TestRecoverLeavesFailedStepsVisible(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	job, steps := seedJob(now)
	job.Attempts = 1
	job, steps = Apply(job, steps, StepResult{Status: model.StepFailed, Detail: "s3 down"}, now)
	if steps[0].Status != model.StepFailed || steps[0].Detail != "s3 down" {
		t.Fatalf("step %+v", steps[0])
	}
	job, steps = MarkStepRunning(job, steps, now.Add(time.Second))
	if steps[0].Status != model.StepRunning {
		t.Fatalf("retry should mark running, got %s", steps[0].Status)
	}
}

func TestBackoffCaps(t *testing.T) {
	if backoff(1) != time.Second {
		t.Fatalf("got %s", backoff(1))
	}
	if backoff(2) != 2*time.Second {
		t.Fatalf("got %s", backoff(2))
	}
	if backoff(20) != 15*time.Minute {
		t.Fatalf("got %s", backoff(20))
	}
}

func seedJob(now time.Time) (model.IngestJob, []model.IngestJobStep) {
	tenant := uuid.New()
	jobID := uuid.New()
	job := model.IngestJob{
		ID:          jobID,
		TenantID:    tenant,
		RecordingID: uuid.New(),
		Status:      model.JobRunning,
		CurrentStep: model.StepVerifyObjects,
		Attempts:    1,
		MaxAttempts: 8,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	return job, model.NewPipelineSteps(tenant, jobID, now)
}
