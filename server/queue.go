package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	jobStatusPending  = "pending"
	jobStatusInflight = "inflight"
	jobStatusDone     = "done"
	jobStatusFailed   = "failed"

	maxBackoff = 15 * time.Minute
)

// IngestJob is a durable unit of work keyed by recording container.
// Jobs are created only when the complete marker is written.
type IngestJob struct {
	ID         string    `json:"id"`
	Container  string    `json:"container"`
	EnqueuedAt time.Time `json:"enqueued_at"`
	Attempts   int       `json:"attempts"`
	NextRetry  time.Time `json:"next_retry"`
	LastError  string    `json:"last_error,omitempty"`
	Status     string    `json:"status"`
}

// JobQueue persists ingest/upload jobs on disk so they survive process restart.
type JobQueue struct {
	dir     string
	storage Storage
	upload  Uploader
	prefix  string
	offload bool

	now     func() time.Time
	stop    chan struct{}
	done    chan struct{}
	started bool
	mu      sync.Mutex
}

func NewJobQueue(dir string, storage Storage, upload Uploader, prefix string, offload bool) (*JobQueue, error) {
	for _, sub := range []string{jobStatusPending, jobStatusInflight, jobStatusDone, jobStatusFailed} {
		if err := os.MkdirAll(filepath.Join(dir, sub), dirPerm); err != nil {
			return nil, err
		}
	}
	if upload == nil {
		upload = localIngestUploader{}
	}
	return &JobQueue{
		dir:     dir,
		storage: storage,
		upload:  upload,
		prefix:  prefix,
		offload: offload,
		now:     time.Now,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}, nil
}

func (q *JobQueue) Enqueue(container string) error {
	if container == "" {
		return errors.New("empty container")
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.hasJob(container) {
		return nil
	}
	job := IngestJob{
		ID:         container,
		Container:  container,
		EnqueuedAt: q.now(),
		NextRetry:  q.now(),
		Status:     jobStatusPending,
	}
	return q.writeJob(jobStatusPending, &job)
}

func (q *JobQueue) hasJob(container string) bool {
	for _, status := range []string{jobStatusPending, jobStatusInflight, jobStatusDone} {
		if _, err := os.Stat(q.jobPath(status, container)); err == nil {
			return true
		}
	}
	return false
}

func (q *JobQueue) HasPending(container string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, err := os.Stat(q.jobPath(jobStatusPending, container))
	if err == nil {
		return true
	}
	_, err = os.Stat(q.jobPath(jobStatusInflight, container))
	return err == nil
}

func (q *JobQueue) HasDone(container string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, err := os.Stat(q.jobPath(jobStatusDone, container))
	return err == nil
}

func (q *JobQueue) PendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, status := range []string{jobStatusPending, jobStatusInflight} {
		entries, err := os.ReadDir(filepath.Join(q.dir, status))
		if err != nil {
			continue
		}
		n += len(entries)
	}
	return n
}

func (q *JobQueue) Start() {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	q.mu.Unlock()
	go q.loop()
}

func (q *JobQueue) Stop() {
	q.mu.Lock()
	if !q.started {
		q.mu.Unlock()
		return
	}
	q.mu.Unlock()
	select {
	case <-q.stop:
	default:
		close(q.stop)
	}
	<-q.done
}

func (q *JobQueue) RecoverOrphans() error {
	q.mu.Lock()
	defer q.mu.Unlock()

	inflight, err := os.ReadDir(filepath.Join(q.dir, jobStatusInflight))
	if err != nil {
		return err
	}
	for _, e := range inflight {
		if e.IsDir() {
			continue
		}
		job, err := q.readJob(jobStatusInflight, strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		job.Status = jobStatusPending
		if err := q.writeJob(jobStatusPending, job); err != nil {
			return err
		}
		os.Remove(q.jobPath(jobStatusInflight, job.Container))
	}

	if q.storage == nil {
		return nil
	}
	containers, err := q.storage.ListContainers()
	if err != nil {
		return err
	}
	for _, c := range containers {
		if !q.storage.Exists(filepath.Join(c, CompleteMarkerName)) {
			continue
		}
		if q.hasJob(c) {
			continue
		}
		job := IngestJob{
			ID:         c,
			Container:  c,
			EnqueuedAt: q.now(),
			NextRetry:  q.now(),
			Status:     jobStatusPending,
		}
		if err := q.writeJob(jobStatusPending, &job); err != nil {
			return err
		}
		slog.Info("recovered complete container", "container", c, "outcome", "enqueued")
	}
	return nil
}

func (q *JobQueue) loop() {
	defer close(q.done)
	_ = q.RecoverOrphans()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-q.stop:
			return
		case <-ticker.C:
			q.processDue()
		}
	}
}

func (q *JobQueue) processDue() {
	q.mu.Lock()
	entries, err := os.ReadDir(filepath.Join(q.dir, jobStatusPending))
	q.mu.Unlock()
	if err != nil {
		return
	}
	for _, e := range entries {
		select {
		case <-q.stop:
			return
		default:
		}
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		container := strings.TrimSuffix(e.Name(), ".json")
		q.runJob(container)
	}
}

func (q *JobQueue) runJob(container string) {
	q.mu.Lock()
	job, err := q.readJob(jobStatusPending, container)
	if err != nil {
		q.mu.Unlock()
		return
	}
	if job.NextRetry.After(q.now()) {
		q.mu.Unlock()
		return
	}
	job.Status = jobStatusInflight
	job.Attempts++
	if err := q.writeJob(jobStatusInflight, job); err != nil {
		q.mu.Unlock()
		return
	}
	os.Remove(q.jobPath(jobStatusPending, container))
	q.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-q.stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	err = q.process(ctx, job)
	q.mu.Lock()
	defer q.mu.Unlock()
	os.Remove(q.jobPath(jobStatusInflight, container))
	if err == nil {
		job.Status = jobStatusDone
		job.LastError = ""
		if werr := q.writeJob(jobStatusDone, job); werr != nil {
			slog.Error("failed to persist done job", "container", container, "err", werr, "outcome", "error")
		}
		slog.Info("ingest job complete", "container", container, "attempts", job.Attempts, "outcome", "done")
		return
	}
	job.LastError = err.Error()
	job.NextRetry = q.now().Add(backoffFor(job.Attempts))
	job.Status = jobStatusPending
	if werr := q.writeJob(jobStatusPending, job); werr != nil {
		slog.Error("failed to persist retry job", "container", container, "err", werr, "outcome", "error")
	}
	slog.Error("ingest job failed", "container", container, "attempts", job.Attempts, "err", err, "outcome", "retry")
}

func (q *JobQueue) process(ctx context.Context, job *IngestJob) error {
	if q.storage == nil {
		return errors.New("storage is not configured")
	}
	if !q.storage.Exists(filepath.Join(job.Container, CompleteMarkerName)) {
		return fmt.Errorf("complete marker missing")
	}
	if !q.offload {
		slog.Info("local ingest complete", "container", job.Container, "outcome", "local")
		return nil
	}
	objects, err := q.storage.ListObjects(job.Container)
	if err != nil {
		return err
	}
	for _, name := range objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		rc, size, err := q.storage.Open(filepath.Join(job.Container, name))
		if err != nil {
			return err
		}
		key := s3ObjectKey(q.prefix, job.Container, name)
		err = q.upload.Upload(ctx, key, rc, size)
		rc.Close()
		if err != nil {
			return fmt.Errorf("upload %s: %w", name, err)
		}
	}
	return nil
}

func backoffFor(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := time.Second
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= maxBackoff {
			return maxBackoff
		}
	}
	return d
}

func (q *JobQueue) jobPath(status, container string) string {
	return filepath.Join(q.dir, status, container+".json")
}

func (q *JobQueue) readJob(status, container string) (*IngestJob, error) {
	data, err := os.ReadFile(q.jobPath(status, container))
	if err != nil {
		return nil, err
	}
	var job IngestJob
	if err := json.Unmarshal(data, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (q *JobQueue) writeJob(status string, job *IngestJob) error {
	job.Status = status
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(q.jobPath(status, job.Container), data)
}

// ProcessOneForTest runs a single pending job immediately. Used by tests.
func (q *JobQueue) ProcessOneForTest(container string) error {
	q.mu.Lock()
	if job, err := q.readJob(jobStatusPending, container); err == nil {
		job.NextRetry = q.now()
		_ = q.writeJob(jobStatusPending, job)
	}
	q.mu.Unlock()
	q.runJob(container)
	if q.HasDone(container) {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	job, err := q.readJob(jobStatusPending, container)
	if err != nil {
		return errors.New("job not completed")
	}
	if job.LastError != "" {
		return errors.New(job.LastError)
	}
	return errors.New("job not completed")
}
