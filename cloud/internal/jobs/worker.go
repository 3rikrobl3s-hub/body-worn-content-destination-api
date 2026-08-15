package jobs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/storage"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/store"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/twelvelabs"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/media"
)

type Worker struct {
	Store     store.Store
	Objects   storage.ObjectStore
	Media     media.Processor
	Twelve    twelvelabs.Client
	WorkerID  string
	PollEvery time.Duration
	StaleAfter time.Duration
	Now       func() time.Time
}

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now().UTC()
}

func (w *Worker) Run(ctx context.Context) error {
	if _, err := w.Store.RecoverStaleJobs(ctx, w.staleAfter(), w.now()); err != nil {
		return err
	}
	tick := time.NewTicker(w.pollEvery())
	defer tick.Stop()
	for {
		if err := w.ProcessOne(ctx); err != nil && err != store.ErrNoJob {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (w *Worker) ProcessOne(ctx context.Context) error {
	job, err := w.Store.ClaimNextJob(ctx, w.workerID(), w.now())
	if err != nil {
		return err
	}
	return w.runJob(ctx, job)
}

func (w *Worker) runJob(ctx context.Context, job model.IngestJob) error {
	rec, err := w.Store.GetRecording(ctx, job.TenantID, job.RecordingID)
	if err != nil {
		return w.failClaim(ctx, job, err)
	}
	rec.Status = model.RecordingProcessing
	_ = w.Store.UpdateRecording(ctx, rec)

	steps := job.Steps
	if len(steps) == 0 {
		steps, err = w.Store.ListJobSteps(ctx, job.TenantID, job.ID)
		if err != nil {
			return w.failClaim(ctx, job, err)
		}
	}

	for {
		job, steps = MarkStepRunning(job, steps, w.now())
		if err := w.Store.SaveJob(ctx, job, steps); err != nil {
			return err
		}
		result := w.execute(ctx, job, rec)
		job, steps = Apply(job, steps, result, w.now())
		if err := w.Store.SaveJob(ctx, job, steps); err != nil {
			return err
		}
		if rec, err = w.Store.GetRecording(ctx, job.TenantID, job.RecordingID); err != nil {
			return err
		}
		switch job.Status {
		case model.JobSucceeded:
			rec.Status = model.RecordingReady
			return w.Store.UpdateRecording(ctx, rec)
		case model.JobFailed:
			rec.Status = model.RecordingFailed
			return w.Store.UpdateRecording(ctx, rec)
		case model.JobRetrying:
			rec.Status = model.RecordingFailed
			_ = w.Store.UpdateRecording(ctx, rec)
			return nil
		case model.JobRunning:
			continue
		default:
			return nil
		}
	}
}

func (w *Worker) execute(ctx context.Context, job model.IngestJob, rec model.Recording) StepResult {
	switch job.CurrentStep {
	case model.StepVerifyObjects:
		return w.stepVerify(ctx, rec)
	case model.StepFFProbe:
		return w.stepProbe(ctx, rec)
	case model.StepRemux:
		return w.stepRemux(ctx, rec)
	case model.StepThumbnail:
		return w.stepThumbnail(ctx, rec)
	case model.StepTwelveLabs:
		return w.stepTwelveLabs(ctx, rec)
	default:
		return StepResult{Status: model.StepFailed, Detail: "unknown step " + job.CurrentStep}
	}
}

func (w *Worker) stepVerify(ctx context.Context, rec model.Recording) StepResult {
	if w.Objects == nil {
		return StepResult{Status: model.StepFailed, Detail: "object storage not configured"}
	}
	objects, err := w.Store.ListRecordingObjects(ctx, rec.TenantID, rec.ID)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	clips := 0
	for _, o := range objects {
		if o.Kind == model.ObjectKindComplete {
			continue
		}
		info, err := w.Objects.Head(ctx, o.ObjectKey)
		if err != nil {
			return StepResult{Status: model.StepFailed, Detail: fmt.Sprintf("verify %s: %v", o.ObjectKey, err)}
		}
		if o.SizeBytes > 0 && info.Size > 0 && o.SizeBytes != info.Size {
			return StepResult{Status: model.StepFailed, Detail: fmt.Sprintf("size mismatch %s: catalog %d store %d", o.ObjectKey, o.SizeBytes, info.Size)}
		}
		if !storage.ChecksumMatch(o.Checksum, info.Checksum) {
			return StepResult{Status: model.StepFailed, Detail: fmt.Sprintf("checksum mismatch %s", o.ObjectKey)}
		}
		if o.Kind == model.ObjectKindClip {
			clips++
		}
	}
	if clips == 0 {
		return StepResult{Status: model.StepFailed, Detail: "no clip objects to verify"}
	}
	return StepResult{Status: model.StepSucceeded, Detail: fmt.Sprintf("verified %d objects", len(objects))}
}

func (w *Worker) stepProbe(ctx context.Context, rec model.Recording) StepResult {
	if w.Media == nil || !w.Media.Available() {
		return StepResult{Status: model.StepFailed, Detail: "ffprobe not available"}
	}
	local, cleanup, err := w.downloadClip(ctx, rec)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	defer cleanup()
	probe, err := w.Media.Probe(ctx, local)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	rec.DurationMS = &probe.DurationMS
	rec.VideoCodec = probe.VideoCodec
	if rec.ContainerType == "" {
		rec.ContainerType = probe.Container
	}
	if err := w.Store.UpdateRecording(ctx, rec); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	return StepResult{Status: model.StepSucceeded, Detail: fmt.Sprintf("codec=%s container=%s duration_ms=%d", probe.VideoCodec, probe.Container, probe.DurationMS)}
}

func (w *Worker) stepRemux(ctx context.Context, rec model.Recording) StepResult {
	if strings.EqualFold(rec.ContainerType, "mp4") || alreadyMP4(rec) {
		return StepResult{Status: model.StepSkipped, Detail: "already mp4"}
	}
	if w.Media == nil || !w.Media.Available() {
		return StepResult{Status: model.StepFailed, Detail: "ffmpeg not available"}
	}
	if w.Objects == nil {
		return StepResult{Status: model.StepFailed, Detail: "object storage not configured"}
	}
	local, cleanup, err := w.downloadClip(ctx, rec)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	defer cleanup()
	tmp, err := os.CreateTemp("", "remux-*.mp4")
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	outPath := tmp.Name()
	tmp.Close()
	defer os.Remove(outPath)
	if err := w.Media.RemuxToMP4(ctx, local, outPath); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	f, err := os.Open(outPath)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	defer f.Close()
	st, _ := f.Stat()
	key := storage.DerivedKey(w.Objects.TenantPrefix(rec.TenantID), rec.ID, "clip.mp4")
	if err := w.Objects.Put(ctx, key, f, st.Size(), "video/mp4"); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	rec.RemuxObjectKey = key
	rec.ContainerType = "mp4"
	if err := w.Store.UpdateRecording(ctx, rec); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	_, _ = w.Store.AddRecordingObject(ctx, model.RecordingObject{
		ID: uuid.New(), TenantID: rec.TenantID, RecordingID: rec.ID,
		ObjectKey: key, SizeBytes: st.Size(), Kind: model.ObjectKindRemux,
	})
	return StepResult{Status: model.StepSucceeded, Detail: "remuxed to " + key}
}

func (w *Worker) stepThumbnail(ctx context.Context, rec model.Recording) StepResult {
	if w.Media == nil || !w.Media.Available() {
		return StepResult{Status: model.StepFailed, Detail: "ffmpeg not available"}
	}
	if w.Objects == nil {
		return StepResult{Status: model.StepFailed, Detail: "object storage not configured"}
	}
	local, cleanup, err := w.downloadForMedia(ctx, rec)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	defer cleanup()
	tmp, err := os.CreateTemp("", "thumb-*.jpg")
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	outPath := tmp.Name()
	tmp.Close()
	defer os.Remove(outPath)
	if err := w.Media.ExtractThumbnail(ctx, local, outPath); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	f, err := os.Open(outPath)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	defer f.Close()
	st, _ := f.Stat()
	key := storage.DerivedKey(w.Objects.TenantPrefix(rec.TenantID), rec.ID, "thumb.jpg")
	if err := w.Objects.Put(ctx, key, f, st.Size(), "image/jpeg"); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	rec.ThumbnailObjectKey = key
	if err := w.Store.UpdateRecording(ctx, rec); err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	_, _ = w.Store.AddRecordingObject(ctx, model.RecordingObject{
		ID: uuid.New(), TenantID: rec.TenantID, RecordingID: rec.ID,
		ObjectKey: key, SizeBytes: st.Size(), Kind: model.ObjectKindThumbnail,
	})
	return StepResult{Status: model.StepSucceeded, Detail: "thumbnail " + key}
}

func (w *Worker) stepTwelveLabs(ctx context.Context, rec model.Recording) StepResult {
	client := w.Twelve
	if client == nil {
		client = twelvelabs.SkipClient{}
	}
	if !client.Configured() {
		return StepResult{Status: model.StepSkipped, Detail: twelvelabs.SkipNotConfigured}
	}
	videoKey := rec.RemuxObjectKey
	if videoKey == "" {
		clip, err := w.firstClip(ctx, rec)
		if err != nil {
			return StepResult{Status: model.StepFailed, Detail: err.Error()}
		}
		videoKey = clip.ObjectKey
	}
	url, err := w.Objects.PresignGet(ctx, videoKey, time.Hour)
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	out, err := client.IndexAndAnalyze(ctx, url, path.Base(videoKey))
	if err != nil {
		return StepResult{Status: model.StepFailed, Detail: err.Error()}
	}
	if out.Skipped {
		reason := out.SkipReason
		if reason == "" {
			reason = twelvelabs.SkipNotConfigured
		}
		return StepResult{Status: model.StepSkipped, Detail: reason}
	}
	write := func(kind, id string) {
		if id == "" {
			return
		}
		_, _ = w.Store.UpsertExternalID(ctx, model.ExternalID{
			TenantID: rec.TenantID, RecordingID: rec.ID,
			Provider: model.ProviderTwelveLabs, Kind: kind, ExternalID: id,
		})
	}
	write(model.ExternalKindIndex, out.IndexID)
	write(model.ExternalKindAsset, out.AssetID)
	write(model.ExternalKindIndexed, out.IndexedAssetID)
	write(model.ExternalKindAnalyze, out.AnalyzeTaskID)
	if out.Summary != "" {
		write(model.ExternalKindSummary, out.Summary)
	}
	return StepResult{Status: model.StepSucceeded, Detail: "indexed asset " + out.IndexedAssetID}
}

func (w *Worker) downloadClip(ctx context.Context, rec model.Recording) (string, func(), error) {
	clip, err := w.firstClip(ctx, rec)
	if err != nil {
		return "", func() {}, err
	}
	return w.downloadKey(ctx, clip.ObjectKey)
}

func (w *Worker) downloadForMedia(ctx context.Context, rec model.Recording) (string, func(), error) {
	if rec.RemuxObjectKey != "" {
		return w.downloadKey(ctx, rec.RemuxObjectKey)
	}
	return w.downloadClip(ctx, rec)
}

func (w *Worker) downloadKey(ctx context.Context, key string) (string, func(), error) {
	if w.Objects == nil {
		return "", func() {}, fmt.Errorf("object storage not configured")
	}
	rc, _, err := w.Objects.Get(ctx, key)
	if err != nil {
		return "", func() {}, err
	}
	defer rc.Close()
	ext := filepath.Ext(key)
	if ext == "" {
		ext = ".bin"
	}
	f, err := os.CreateTemp("", "clip-*"+ext)
	if err != nil {
		return "", func() {}, err
	}
	if _, err := io.Copy(f, rc); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", func() {}, err
	}
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}

func (w *Worker) firstClip(ctx context.Context, rec model.Recording) (model.RecordingObject, error) {
	objects, err := w.Store.ListRecordingObjects(ctx, rec.TenantID, rec.ID)
	if err != nil {
		return model.RecordingObject{}, err
	}
	for _, o := range objects {
		if o.Kind == model.ObjectKindClip || o.Kind == model.ObjectKindRemux {
			return o, nil
		}
	}
	return model.RecordingObject{}, fmt.Errorf("no clip object")
}

func (w *Worker) failClaim(ctx context.Context, job model.IngestJob, err error) error {
	job.Status = model.JobRetrying
	job.LastError = err.Error()
	job.LockedAt = nil
	job.LockedBy = ""
	retry := w.now().Add(time.Second)
	job.NextRetryAt = &retry
	_ = w.Store.SaveJob(ctx, job, job.Steps)
	return err
}

func (w *Worker) workerID() string {
	if w.WorkerID != "" {
		return w.WorkerID
	}
	return "catalog-worker"
}

func (w *Worker) pollEvery() time.Duration {
	if w.PollEvery > 0 {
		return w.PollEvery
	}
	return 2 * time.Second
}

func (w *Worker) staleAfter() time.Duration {
	if w.StaleAfter > 0 {
		return w.StaleAfter
	}
	return 15 * time.Minute
}

func alreadyMP4(rec model.Recording) bool {
	if strings.HasSuffix(strings.ToLower(rec.RemuxObjectKey), ".mp4") {
		return true
	}
	return false
}
