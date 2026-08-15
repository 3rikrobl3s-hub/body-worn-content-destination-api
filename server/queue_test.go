package server

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingUploader struct {
	mu   sync.Mutex
	keys []string
	err  error
}

func (r *recordingUploader) Upload(_ context.Context, key string, body io.Reader, _ int64) error {
	_, _ = io.Copy(io.Discard, body)
	r.mu.Lock()
	r.keys = append(r.keys, key)
	r.mu.Unlock()
	return r.err
}

func (r *recordingUploader) HealthCheck(context.Context) error { return nil }

func (r *recordingUploader) Keys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.keys))
	copy(out, r.keys)
	return out
}

func TestQueueEnqueueIdempotentAndPersistent(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(root, queueDirName)
	q, err := NewJobQueue(dir, store, localIngestUploader{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("rec1"); err != nil {
		t.Fatal(err)
	}
	if !q.HasPending("rec1") {
		t.Fatal("expected pending job")
	}
	if q.PendingCount() != 1 {
		t.Fatalf("pending %d", q.PendingCount())
	}

	q2, err := NewJobQueue(dir, store, localIngestUploader{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !q2.HasPending("rec1") {
		t.Fatal("queue must survive process restart")
	}
}

func TestQueueProcessLocalComplete(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}
	q, err := NewJobQueue(filepath.Join(root, queueDirName), store, localIngestUploader{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOneForTest("rec1"); err != nil {
		t.Fatal(err)
	}
	if !q.HasDone("rec1") {
		t.Fatal("expected done job")
	}
}

func TestQueueUploadsOnlyAfterComplete(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteObject("rec1", "clip.mkv", strings.NewReader("video"), ""); err != nil {
		t.Fatal(err)
	}
	up := &recordingUploader{}
	q, err := NewJobQueue(filepath.Join(root, queueDirName), store, up, "ingest", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOneForTest("rec1"); err == nil {
		t.Fatal("upload must not succeed without complete marker")
	}
	if len(up.Keys()) != 0 {
		t.Fatalf("uploaded %v before complete", up.Keys())
	}

	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOneForTest("rec1"); err != nil {
		t.Fatal(err)
	}
	keys := up.Keys()
	if len(keys) < 2 {
		t.Fatalf("expected clip and complete marker uploads, got %v", keys)
	}
	foundClip := false
	for _, k := range keys {
		if k == "ingest/rec1/clip.mkv" {
			foundClip = true
		}
	}
	if !foundClip {
		t.Fatalf("missing clip key in %v", keys)
	}
}

func TestQueueRetryBackoff(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}
	up := &recordingUploader{err: errors.New("s3 down")}
	q, err := NewJobQueue(filepath.Join(root, queueDirName), store, up, "", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	q.now = func() time.Time { return now }
	if err := q.Enqueue("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOneForTest("rec1"); err == nil {
		t.Fatal("expected failure")
	}
	if q.HasDone("rec1") {
		t.Fatal("failed job must not be done")
	}
	if !q.HasPending("rec1") {
		t.Fatal("failed job must return to pending")
	}
}

func TestQueueRecoverOrphans(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}
	q, err := NewJobQueue(filepath.Join(root, queueDirName), store, localIngestUploader{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.RecoverOrphans(); err != nil {
		t.Fatal(err)
	}
	if !q.HasPending("rec1") {
		t.Fatal("complete container without a job should be enqueued on recover")
	}
}

func TestBackoffFor(t *testing.T) {
	if backoffFor(1) != time.Second {
		t.Fatalf("got %s", backoffFor(1))
	}
	if backoffFor(2) != 2*time.Second {
		t.Fatalf("got %s", backoffFor(2))
	}
	if backoffFor(20) != maxBackoff {
		t.Fatalf("got %s", backoffFor(20))
	}
}
