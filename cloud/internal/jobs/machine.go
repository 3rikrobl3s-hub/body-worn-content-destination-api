package jobs

import (
	"fmt"
	"time"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

// StepResult is the outcome of one pipeline step.
type StepResult struct {
	Status string
	Detail string
}

// Apply records result onto the current step and advances the job.
// Failed steps that still have retries become retrying; exhausted jobs fail.
func Apply(job model.IngestJob, steps []model.IngestJobStep, result StepResult, now time.Time) (model.IngestJob, []model.IngestJobStep) {
	steps = cloneSteps(steps)
	idx := indexOf(steps, job.CurrentStep)
	if idx < 0 {
		idx = firstIncomplete(steps)
	}
	if idx < 0 {
		job.Status = model.JobSucceeded
		job.LastError = ""
		job.LockedAt = nil
		job.LockedBy = ""
		job.NextRetryAt = nil
		job.UpdatedAt = now
		return job, steps
	}

	st := steps[idx]
	st.Status = result.Status
	st.Detail = result.Detail
	if st.StartedAt == nil {
		t := now
		st.StartedAt = &t
	}
	fin := now
	st.FinishedAt = &fin
	steps[idx] = st

	switch result.Status {
	case model.StepSucceeded, model.StepSkipped:
		next := nextPending(steps, idx+1)
		if next == "" {
			job.Status = model.JobSucceeded
			job.CurrentStep = steps[len(steps)-1].Step
			job.LastError = ""
			job.LockedAt = nil
			job.LockedBy = ""
			job.NextRetryAt = nil
		} else {
			job.CurrentStep = next
			job.Status = model.JobRunning
			job.LastError = ""
		}
	case model.StepFailed:
		job.LastError = result.Detail
		if job.Attempts >= job.MaxAttempts {
			job.Status = model.JobFailed
			job.LockedAt = nil
			job.LockedBy = ""
			job.NextRetryAt = nil
		} else {
			job.Status = model.JobRetrying
			delay := backoff(job.Attempts)
			retry := now.Add(delay)
			job.NextRetryAt = &retry
			job.LockedAt = nil
			job.LockedBy = ""
			// Leave the failed step as failed so it is visible; a retry
			// resets it to running when the worker claims the job again.
		}
	default:
		job.LastError = fmt.Sprintf("unknown step status %q", result.Status)
		job.Status = model.JobFailed
		job.LockedAt = nil
		job.LockedBy = ""
	}
	job.UpdatedAt = now
	return job, steps
}

// MarkStepRunning sets the current step to running when a worker claims it.
func MarkStepRunning(job model.IngestJob, steps []model.IngestJobStep, now time.Time) (model.IngestJob, []model.IngestJobStep) {
	steps = cloneSteps(steps)
	idx := indexOf(steps, job.CurrentStep)
	if idx < 0 {
		idx = firstIncomplete(steps)
		if idx >= 0 {
			job.CurrentStep = steps[idx].Step
		}
	}
	if idx >= 0 {
		st := steps[idx]
		st.Status = model.StepRunning
		t := now
		st.StartedAt = &t
		st.FinishedAt = nil
		st.Detail = ""
		steps[idx] = st
	}
	job.Status = model.JobRunning
	job.UpdatedAt = now
	return job, steps
}

func backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := time.Second
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= 15*time.Minute {
			return 15 * time.Minute
		}
	}
	return d
}

func cloneSteps(in []model.IngestJobStep) []model.IngestJobStep {
	out := make([]model.IngestJobStep, len(in))
	copy(out, in)
	return out
}

func indexOf(steps []model.IngestJobStep, name string) int {
	for i, s := range steps {
		if s.Step == name {
			return i
		}
	}
	return -1
}

func firstIncomplete(steps []model.IngestJobStep) int {
	for i, s := range steps {
		if s.Status == model.StepPending || s.Status == model.StepRunning || s.Status == model.StepFailed {
			return i
		}
	}
	return -1
}

func nextPending(steps []model.IngestJobStep, from int) string {
	for i := from; i < len(steps); i++ {
		if steps[i].Status == model.StepPending || steps[i].Status == model.StepFailed {
			return steps[i].Step
		}
	}
	return ""
}
