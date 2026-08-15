package store

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/migrations"
)

func TestMigrationDeclaresRequiredTablesAndTenantID(t *testing.T) {
	body, err := fs.ReadFile(migrations.FS, "001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(body)
	required := []string{
		"CREATE TABLE tenants",
		"CREATE TABLE sites",
		"CREATE TABLE devices",
		"CREATE TABLE recordings",
		"CREATE TABLE ingest_jobs",
		"CREATE TABLE recording_objects",
		"CREATE TABLE external_ids",
	}
	for _, frag := range required {
		if !strings.Contains(sql, frag) {
			t.Fatalf("migration missing %s", frag)
		}
	}
	for _, table := range []string{"tenants", "sites", "devices", "recordings", "recording_objects", "ingest_jobs", "ingest_job_steps", "external_ids"} {
		if !strings.Contains(sql, table) {
			t.Fatalf("missing table %s", table)
		}
	}
	// Every catalog table is tenant-scoped (tenants.tenant_id is the PK).
	if !strings.Contains(sql, "tenant_id UUID PRIMARY KEY") {
		t.Fatal("tenants.tenant_id must be the primary key")
	}
	count := strings.Count(sql, "tenant_id UUID NOT NULL")
	if count < 7 {
		t.Fatalf("expected tenant_id on child tables, found %d", count)
	}
}

func TestMemoryAcceptCompleteRecordingIsIdempotentAndTenantScoped(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	tenant, err := mem.CreateTenant(ctx, model.Tenant{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mem.CreateTenant(ctx, model.Tenant{Slug: "other", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	rec := model.Recording{TenantID: tenant.TenantID, ContainerID: "user_dev_20240101T000000Z"}
	objects := []model.RecordingObject{{
		ObjectKey: "tenants/" + tenant.TenantID.String() + "/clip.mkv",
		Checksum:  "abc",
		Kind:      model.ObjectKindClip,
	}}
	got, job, created, err := mem.AcceptCompleteRecording(ctx, rec, objects, 4)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if job.Status != model.JobPending || job.CurrentStep != model.StepVerifyObjects {
		t.Fatalf("job %+v", job)
	}
	if len(job.Steps) != len(model.Pipeline) {
		t.Fatalf("steps %d", len(job.Steps))
	}

	again, job2, created2, err := mem.AcceptCompleteRecording(ctx, rec, objects, 4)
	if err != nil || created2 {
		t.Fatalf("idempotent created=%v err=%v", created2, err)
	}
	if again.ID != got.ID || job2.ID != job.ID {
		t.Fatal("duplicate complete event must reuse recording and job")
	}

	if _, err := mem.GetRecording(ctx, other.TenantID, got.ID); err != ErrNotFound {
		t.Fatal("recordings must not leak across tenants")
	}
}

func TestMemoryClaimSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	tenant, err := mem.CreateTenant(ctx, model.Tenant{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	_, job, _, err := mem.AcceptCompleteRecording(ctx, model.Recording{TenantID: tenant.TenantID, ContainerID: "c1"}, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	claimed, err := mem.ClaimNextJob(ctx, "w1", now)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ID != job.ID || claimed.Attempts != 1 {
		t.Fatalf("%+v", claimed)
	}
	n, err := mem.RecoverStaleJobs(ctx, time.Minute, now.Add(2*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("recovered %d err=%v", n, err)
	}
	again, err := mem.ClaimNextJob(ctx, "w2", now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != job.ID {
		t.Fatal("recovered job must be claimable")
	}
}

func TestMemoryRejectsUnknownTenant(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	_, _, _, err := mem.AcceptCompleteRecording(ctx, model.Recording{TenantID: uuid.New(), ContainerID: "c"}, nil, 1)
	if err != ErrTenantMissing {
		t.Fatalf("got %v", err)
	}
}
