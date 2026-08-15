package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres {
	return &Postgres{pool: pool}
}

func (p *Postgres) CreateTenant(ctx context.Context, t model.Tenant) (model.Tenant, error) {
	if t.TenantID == uuid.Nil {
		t.TenantID = uuid.New()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO tenants (tenant_id, slug, name)
		VALUES ($1, $2, $3)
		RETURNING created_at, updated_at`,
		t.TenantID, t.Slug, t.Name,
	).Scan(&t.CreatedAt, &t.UpdatedAt)
	if isUnique(err) {
		return model.Tenant{}, ErrConflict
	}
	return t, err
}

func (p *Postgres) GetTenant(ctx context.Context, id uuid.UUID) (model.Tenant, error) {
	var t model.Tenant
	err := p.pool.QueryRow(ctx, `
		SELECT tenant_id, slug, name, created_at, updated_at
		FROM tenants WHERE tenant_id = $1`, id,
	).Scan(&t.TenantID, &t.Slug, &t.Name, &t.CreatedAt, &t.UpdatedAt)
	return t, mapNotFound(err)
}

func (p *Postgres) CreateSite(ctx context.Context, s model.Site) (model.Site, error) {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO sites (id, tenant_id, external_id, name)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at, updated_at`,
		s.ID, s.TenantID, s.ExternalID, s.Name,
	).Scan(&s.CreatedAt, &s.UpdatedAt)
	if isFK(err) {
		return model.Site{}, ErrTenantMissing
	}
	if isUnique(err) {
		return model.Site{}, ErrConflict
	}
	return s, err
}

func (p *Postgres) GetSite(ctx context.Context, tenantID, id uuid.UUID) (model.Site, error) {
	var s model.Site
	err := p.pool.QueryRow(ctx, `
		SELECT id, tenant_id, external_id, name, created_at, updated_at
		FROM sites WHERE tenant_id = $1 AND id = $2`, tenantID, id,
	).Scan(&s.ID, &s.TenantID, &s.ExternalID, &s.Name, &s.CreatedAt, &s.UpdatedAt)
	return s, mapNotFound(err)
}

func (p *Postgres) UpsertSite(ctx context.Context, tenantID uuid.UUID, externalID, name string) (model.Site, error) {
	if name == "" {
		name = externalID
	}
	var s model.Site
	err := p.pool.QueryRow(ctx, `
		INSERT INTO sites (tenant_id, external_id, name)
		VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, external_id) DO UPDATE
		SET name = EXCLUDED.name, updated_at = now()
		RETURNING id, tenant_id, external_id, name, created_at, updated_at`,
		tenantID, externalID, name,
	).Scan(&s.ID, &s.TenantID, &s.ExternalID, &s.Name, &s.CreatedAt, &s.UpdatedAt)
	if isFK(err) {
		return model.Site{}, ErrTenantMissing
	}
	return s, err
}

func (p *Postgres) ListSites(ctx context.Context, tenantID uuid.UUID) ([]model.Site, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, external_id, name, created_at, updated_at
		FROM sites WHERE tenant_id = $1 ORDER BY created_at`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Site{}
	for rows.Next() {
		var s model.Site
		if err := rows.Scan(&s.ID, &s.TenantID, &s.ExternalID, &s.Name, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateDevice(ctx context.Context, d model.Device) (model.Device, error) {
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO devices (id, tenant_id, site_id, serial_number, name, model)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at, updated_at`,
		d.ID, d.TenantID, d.SiteID, d.SerialNumber, d.Name, d.Model,
	).Scan(&d.CreatedAt, &d.UpdatedAt)
	if isFK(err) {
		return model.Device{}, ErrTenantMissing
	}
	if isUnique(err) {
		return model.Device{}, ErrConflict
	}
	return d, err
}

func (p *Postgres) GetDevice(ctx context.Context, tenantID, id uuid.UUID) (model.Device, error) {
	var d model.Device
	err := p.pool.QueryRow(ctx, `
		SELECT id, tenant_id, site_id, serial_number, name, model, created_at, updated_at
		FROM devices WHERE tenant_id = $1 AND id = $2`, tenantID, id,
	).Scan(&d.ID, &d.TenantID, &d.SiteID, &d.SerialNumber, &d.Name, &d.Model, &d.CreatedAt, &d.UpdatedAt)
	return d, mapNotFound(err)
}

func (p *Postgres) UpsertDevice(ctx context.Context, tenantID uuid.UUID, siteID *uuid.UUID, serial, name, modelName string) (model.Device, error) {
	var d model.Device
	err := p.pool.QueryRow(ctx, `
		INSERT INTO devices (tenant_id, site_id, serial_number, name, model)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (tenant_id, serial_number) DO UPDATE
		SET name = CASE WHEN EXCLUDED.name = '' THEN devices.name ELSE EXCLUDED.name END,
		    model = CASE WHEN EXCLUDED.model = '' THEN devices.model ELSE EXCLUDED.model END,
		    site_id = COALESCE(EXCLUDED.site_id, devices.site_id),
		    updated_at = now()
		RETURNING id, tenant_id, site_id, serial_number, name, model, created_at, updated_at`,
		tenantID, siteID, serial, name, modelName,
	).Scan(&d.ID, &d.TenantID, &d.SiteID, &d.SerialNumber, &d.Name, &d.Model, &d.CreatedAt, &d.UpdatedAt)
	if isFK(err) {
		return model.Device{}, ErrTenantMissing
	}
	return d, err
}

func (p *Postgres) ListDevices(ctx context.Context, tenantID uuid.UUID) ([]model.Device, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, site_id, serial_number, name, model, created_at, updated_at
		FROM devices WHERE tenant_id = $1 ORDER BY created_at`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Device{}
	for rows.Next() {
		var d model.Device
		if err := rows.Scan(&d.ID, &d.TenantID, &d.SiteID, &d.SerialNumber, &d.Name, &d.Model, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (p *Postgres) AcceptCompleteRecording(ctx context.Context, rec model.Recording, objects []model.RecordingObject, maxAttempts int) (model.Recording, model.IngestJob, bool, error) {
	if maxAttempts < 1 {
		maxAttempts = 8
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.Recording{}, model.IngestJob{}, false, err
	}
	defer tx.Rollback(ctx)

	var existing model.Recording
	err = tx.QueryRow(ctx, `
		SELECT id, tenant_id, site_id, device_id, container_id, status, container_type,
		       duration_ms, video_codec, remux_object_key, thumbnail_object_key, created_at, updated_at
		FROM recordings WHERE tenant_id = $1 AND container_id = $2`,
		rec.TenantID, rec.ContainerID,
	).Scan(&existing.ID, &existing.TenantID, &existing.SiteID, &existing.DeviceID, &existing.ContainerID,
		&existing.Status, &existing.ContainerType, &existing.DurationMS, &existing.VideoCodec,
		&existing.RemuxObjectKey, &existing.ThumbnailObjectKey, &existing.CreatedAt, &existing.UpdatedAt)
	if err == nil {
		job, err := p.loadJobByRecording(ctx, tx, existing.TenantID, existing.ID)
		if err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
		return existing, job, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return model.Recording{}, model.IngestJob{}, false, err
	}

	if rec.ID == uuid.Nil {
		rec.ID = uuid.New()
	}
	if rec.Status == "" {
		rec.Status = model.RecordingPending
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO recordings (id, tenant_id, site_id, device_id, container_id, status, container_type)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at, updated_at`,
		rec.ID, rec.TenantID, rec.SiteID, rec.DeviceID, rec.ContainerID, rec.Status, rec.ContainerType,
	).Scan(&rec.CreatedAt, &rec.UpdatedAt)
	if isFK(err) {
		return model.Recording{}, model.IngestJob{}, false, ErrTenantMissing
	}
	if err != nil {
		return model.Recording{}, model.IngestJob{}, false, err
	}

	for _, o := range objects {
		if o.ID == uuid.Nil {
			o.ID = uuid.New()
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO recording_objects (id, tenant_id, recording_id, object_key, checksum, size_bytes, kind)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			o.ID, rec.TenantID, rec.ID, o.ObjectKey, o.Checksum, o.SizeBytes, o.Kind,
		); err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
	}

	job := model.IngestJob{
		ID:          uuid.New(),
		TenantID:    rec.TenantID,
		RecordingID: rec.ID,
		Status:      model.JobPending,
		CurrentStep: model.StepVerifyObjects,
		MaxAttempts: maxAttempts,
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO ingest_jobs (id, tenant_id, recording_id, status, current_step, max_attempts)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at, updated_at`,
		job.ID, job.TenantID, job.RecordingID, job.Status, job.CurrentStep, job.MaxAttempts,
	).Scan(&job.CreatedAt, &job.UpdatedAt)
	if err != nil {
		return model.Recording{}, model.IngestJob{}, false, err
	}
	for _, st := range model.NewPipelineSteps(rec.TenantID, job.ID, time.Now().UTC()) {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ingest_job_steps (id, tenant_id, job_id, step, status)
			VALUES ($1, $2, $3, $4, $5)`,
			st.ID, st.TenantID, st.JobID, st.Step, st.Status,
		); err != nil {
			return model.Recording{}, model.IngestJob{}, false, err
		}
		job.Steps = append(job.Steps, st)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Recording{}, model.IngestJob{}, false, err
	}
	return rec, job, true, nil
}

func (p *Postgres) GetRecording(ctx context.Context, tenantID, id uuid.UUID) (model.Recording, error) {
	return scanRecording(p.pool.QueryRow(ctx, recordingSelect+` WHERE tenant_id = $1 AND id = $2`, tenantID, id))
}

func (p *Postgres) ListRecordings(ctx context.Context, tenantID uuid.UUID) ([]model.Recording, error) {
	rows, err := p.pool.Query(ctx, recordingSelect+` WHERE tenant_id = $1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Recording{}
	for rows.Next() {
		r, err := scanRecording(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) UpdateRecording(ctx context.Context, rec model.Recording) error {
	tag, err := p.pool.Exec(ctx, `
		UPDATE recordings SET
			status = $3, container_type = $4, duration_ms = $5, video_codec = $6,
			remux_object_key = $7, thumbnail_object_key = $8, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`,
		rec.TenantID, rec.ID, rec.Status, rec.ContainerType, rec.DurationMS, rec.VideoCodec,
		rec.RemuxObjectKey, rec.ThumbnailObjectKey,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) ListRecordingObjects(ctx context.Context, tenantID, recordingID uuid.UUID) ([]model.RecordingObject, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, recording_id, object_key, checksum, size_bytes, kind, created_at
		FROM recording_objects WHERE tenant_id = $1 AND recording_id = $2 ORDER BY created_at`,
		tenantID, recordingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RecordingObject{}
	for rows.Next() {
		var o model.RecordingObject
		if err := rows.Scan(&o.ID, &o.TenantID, &o.RecordingID, &o.ObjectKey, &o.Checksum, &o.SizeBytes, &o.Kind, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (p *Postgres) AddRecordingObject(ctx context.Context, obj model.RecordingObject) (model.RecordingObject, error) {
	if obj.ID == uuid.Nil {
		obj.ID = uuid.New()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO recording_objects (id, tenant_id, recording_id, object_key, checksum, size_bytes, kind)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (tenant_id, recording_id, object_key) DO UPDATE
		SET checksum = EXCLUDED.checksum, size_bytes = EXCLUDED.size_bytes, kind = EXCLUDED.kind
		RETURNING id, created_at`,
		obj.ID, obj.TenantID, obj.RecordingID, obj.ObjectKey, obj.Checksum, obj.SizeBytes, obj.Kind,
	).Scan(&obj.ID, &obj.CreatedAt)
	return obj, err
}

func (p *Postgres) GetJob(ctx context.Context, tenantID, id uuid.UUID) (model.IngestJob, error) {
	j, err := scanJob(p.pool.QueryRow(ctx, jobSelect+` WHERE tenant_id = $1 AND id = $2`, tenantID, id))
	if err != nil {
		return model.IngestJob{}, err
	}
	j.Steps, err = p.ListJobSteps(ctx, tenantID, id)
	return j, err
}

func (p *Postgres) ListJobs(ctx context.Context, tenantID uuid.UUID) ([]model.IngestJob, error) {
	rows, err := p.pool.Query(ctx, jobSelect+` WHERE tenant_id = $1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.IngestJob{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		j.Steps, err = p.ListJobSteps(ctx, tenantID, j.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (p *Postgres) ListJobSteps(ctx context.Context, tenantID, jobID uuid.UUID) ([]model.IngestJobStep, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, job_id, step, status, detail, started_at, finished_at
		FROM ingest_job_steps WHERE tenant_id = $1 AND job_id = $2`, tenantID, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byName := map[string]model.IngestJobStep{}
	for rows.Next() {
		var s model.IngestJobStep
		if err := rows.Scan(&s.ID, &s.TenantID, &s.JobID, &s.Step, &s.Status, &s.Detail, &s.StartedAt, &s.FinishedAt); err != nil {
			return nil, err
		}
		byName[s.Step] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]model.IngestJobStep, 0, len(model.Pipeline))
	for _, name := range model.Pipeline {
		if s, ok := byName[name]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (p *Postgres) ClaimNextJob(ctx context.Context, workerID string, now time.Time) (model.IngestJob, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.IngestJob{}, err
	}
	defer tx.Rollback(ctx)

	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT id FROM ingest_jobs
		WHERE status = 'pending'
		   OR (status = 'retrying' AND (next_retry_at IS NULL OR next_retry_at <= $1))
		ORDER BY created_at
		FOR UPDATE SKIP LOCKED
		LIMIT 1`, now).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.IngestJob{}, ErrNoJob
	}
	if err != nil {
		return model.IngestJob{}, err
	}

	j, err := scanJob(tx.QueryRow(ctx, jobSelect+` WHERE id = $1`, id))
	if err != nil {
		return model.IngestJob{}, err
	}
	j.Status = model.JobRunning
	j.Attempts++
	j.LockedBy = workerID
	t := now
	j.LockedAt = &t
	if _, err := tx.Exec(ctx, `
		UPDATE ingest_jobs SET status = $2, attempts = $3, locked_by = $4, locked_at = $5, updated_at = $5
		WHERE id = $1`, j.ID, j.Status, j.Attempts, j.LockedBy, now); err != nil {
		return model.IngestJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.IngestJob{}, err
	}
	j.Steps, err = p.ListJobSteps(ctx, j.TenantID, j.ID)
	return j, err
}

func (p *Postgres) SaveJob(ctx context.Context, job model.IngestJob, steps []model.IngestJobStep) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE ingest_jobs SET
			status = $3, current_step = $4, attempts = $5, max_attempts = $6,
			last_error = $7, next_retry_at = $8, locked_at = $9, locked_by = $10, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`,
		job.TenantID, job.ID, job.Status, job.CurrentStep, job.Attempts, job.MaxAttempts,
		job.LastError, job.NextRetryAt, job.LockedAt, job.LockedBy,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	for _, st := range steps {
		if _, err := tx.Exec(ctx, `
			UPDATE ingest_job_steps SET
				status = $4, detail = $5, started_at = $6, finished_at = $7
			WHERE tenant_id = $1 AND job_id = $2 AND id = $3`,
			st.TenantID, st.JobID, st.ID, st.Status, st.Detail, st.StartedAt, st.FinishedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (p *Postgres) RecoverStaleJobs(ctx context.Context, staleAfter time.Duration, now time.Time) (int, error) {
	cutoff := now.Add(-staleAfter)
	tag, err := p.pool.Exec(ctx, `
		UPDATE ingest_jobs
		SET status = 'retrying', locked_at = NULL, locked_by = '',
		    last_error = 'recovered stale lock after process restart', updated_at = $1
		WHERE status = 'running' AND locked_at IS NOT NULL AND locked_at < $2`,
		now, cutoff)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (p *Postgres) UpsertExternalID(ctx context.Context, ext model.ExternalID) (model.ExternalID, error) {
	if ext.ID == uuid.Nil {
		ext.ID = uuid.New()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO external_ids (id, tenant_id, recording_id, provider, kind, external_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, recording_id, provider, kind) DO UPDATE
		SET external_id = EXCLUDED.external_id, updated_at = now()
		RETURNING id, created_at, updated_at`,
		ext.ID, ext.TenantID, ext.RecordingID, ext.Provider, ext.Kind, ext.ExternalID,
	).Scan(&ext.ID, &ext.CreatedAt, &ext.UpdatedAt)
	return ext, err
}

func (p *Postgres) ListExternalIDs(ctx context.Context, tenantID, recordingID uuid.UUID) ([]model.ExternalID, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, recording_id, provider, kind, external_id, created_at, updated_at
		FROM external_ids WHERE tenant_id = $1 AND recording_id = $2`, tenantID, recordingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ExternalID{}
	for rows.Next() {
		var e model.ExternalID
		if err := rows.Scan(&e.ID, &e.TenantID, &e.RecordingID, &e.Provider, &e.Kind, &e.ExternalID, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) loadJobByRecording(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, tenantID, recordingID uuid.UUID) (model.IngestJob, error) {
	j, err := scanJob(q.QueryRow(ctx, jobSelect+` WHERE tenant_id = $1 AND recording_id = $2`, tenantID, recordingID))
	if err != nil {
		return model.IngestJob{}, err
	}
	j.Steps, err = p.ListJobSteps(ctx, tenantID, j.ID)
	return j, err
}

const recordingSelect = `
	SELECT id, tenant_id, site_id, device_id, container_id, status, container_type,
	       duration_ms, video_codec, remux_object_key, thumbnail_object_key, created_at, updated_at
	FROM recordings`

const jobSelect = `
	SELECT id, tenant_id, recording_id, status, current_step, attempts, max_attempts,
	       last_error, next_retry_at, locked_at, locked_by, created_at, updated_at
	FROM ingest_jobs`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRecording(row rowScanner) (model.Recording, error) {
	var r model.Recording
	err := row.Scan(&r.ID, &r.TenantID, &r.SiteID, &r.DeviceID, &r.ContainerID, &r.Status, &r.ContainerType,
		&r.DurationMS, &r.VideoCodec, &r.RemuxObjectKey, &r.ThumbnailObjectKey, &r.CreatedAt, &r.UpdatedAt)
	return r, mapNotFound(err)
}

func scanJob(row rowScanner) (model.IngestJob, error) {
	var j model.IngestJob
	err := row.Scan(&j.ID, &j.TenantID, &j.RecordingID, &j.Status, &j.CurrentStep, &j.Attempts, &j.MaxAttempts,
		&j.LastError, &j.NextRetryAt, &j.LockedAt, &j.LockedBy, &j.CreatedAt, &j.UpdatedAt)
	return j, mapNotFound(err)
}

func mapNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func isUnique(err error) bool {
	return err != nil && (contains(err.Error(), "duplicate key") || contains(err.Error(), "unique constraint"))
}

func isFK(err error) bool {
	return err != nil && contains(err.Error(), "foreign key")
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
