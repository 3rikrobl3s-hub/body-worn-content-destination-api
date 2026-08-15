package store

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

// Memory is an in-process catalog used by unit tests.
type Memory struct {
	mu         sync.Mutex
	tenants    map[uuid.UUID]model.Tenant
	sites      map[uuid.UUID]model.Site
	devices    map[uuid.UUID]model.Device
	recordings map[uuid.UUID]model.Recording
	objects    map[uuid.UUID]model.RecordingObject
	jobs       map[uuid.UUID]model.IngestJob
	steps      map[uuid.UUID]model.IngestJobStep
	externals  map[uuid.UUID]model.ExternalID
}

func NewMemory() *Memory {
	return &Memory{
		tenants:    map[uuid.UUID]model.Tenant{},
		sites:      map[uuid.UUID]model.Site{},
		devices:    map[uuid.UUID]model.Device{},
		recordings: map[uuid.UUID]model.Recording{},
		objects:    map[uuid.UUID]model.RecordingObject{},
		jobs:       map[uuid.UUID]model.IngestJob{},
		steps:      map[uuid.UUID]model.IngestJobStep{},
		externals:  map[uuid.UUID]model.ExternalID{},
	}
}

func (m *Memory) CreateTenant(_ context.Context, t model.Tenant) (model.Tenant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.TenantID == uuid.Nil {
		t.TenantID = uuid.New()
	}
	now := time.Now().UTC()
	t.CreatedAt = now
	t.UpdatedAt = now
	for _, existing := range m.tenants {
		if existing.Slug == t.Slug {
			return model.Tenant{}, ErrConflict
		}
	}
	m.tenants[t.TenantID] = t
	return t, nil
}

func (m *Memory) GetTenant(_ context.Context, id uuid.UUID) (model.Tenant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tenants[id]
	if !ok {
		return model.Tenant{}, ErrNotFound
	}
	return t, nil
}

func (m *Memory) CreateSite(_ context.Context, s model.Site) (model.Site, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[s.TenantID]; !ok {
		return model.Site{}, ErrTenantMissing
	}
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	now := time.Now().UTC()
	s.CreatedAt = now
	s.UpdatedAt = now
	for _, existing := range m.sites {
		if existing.TenantID == s.TenantID && existing.ExternalID == s.ExternalID {
			return model.Site{}, ErrConflict
		}
	}
	m.sites[s.ID] = s
	return s, nil
}

func (m *Memory) GetSite(_ context.Context, tenantID, id uuid.UUID) (model.Site, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sites[id]
	if !ok || s.TenantID != tenantID {
		return model.Site{}, ErrNotFound
	}
	return s, nil
}

func (m *Memory) UpsertSite(_ context.Context, tenantID uuid.UUID, externalID, name string) (model.Site, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[tenantID]; !ok {
		return model.Site{}, ErrTenantMissing
	}
	for _, s := range m.sites {
		if s.TenantID == tenantID && s.ExternalID == externalID {
			if name != "" && s.Name != name {
				s.Name = name
				s.UpdatedAt = time.Now().UTC()
				m.sites[s.ID] = s
			}
			return s, nil
		}
	}
	now := time.Now().UTC()
	s := model.Site{ID: uuid.New(), TenantID: tenantID, ExternalID: externalID, Name: name, CreatedAt: now, UpdatedAt: now}
	if s.Name == "" {
		s.Name = externalID
	}
	m.sites[s.ID] = s
	return s, nil
}

func (m *Memory) ListSites(_ context.Context, tenantID uuid.UUID) ([]model.Site, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Site{}
	for _, s := range m.sites {
		if s.TenantID == tenantID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *Memory) CreateDevice(_ context.Context, d model.Device) (model.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[d.TenantID]; !ok {
		return model.Device{}, ErrTenantMissing
	}
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	now := time.Now().UTC()
	d.CreatedAt = now
	d.UpdatedAt = now
	for _, existing := range m.devices {
		if existing.TenantID == d.TenantID && existing.SerialNumber == d.SerialNumber {
			return model.Device{}, ErrConflict
		}
	}
	m.devices[d.ID] = d
	return d, nil
}

func (m *Memory) GetDevice(_ context.Context, tenantID, id uuid.UUID) (model.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.TenantID != tenantID {
		return model.Device{}, ErrNotFound
	}
	return d, nil
}

func (m *Memory) UpsertDevice(_ context.Context, tenantID uuid.UUID, siteID *uuid.UUID, serial, name, modelName string) (model.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[tenantID]; !ok {
		return model.Device{}, ErrTenantMissing
	}
	for _, d := range m.devices {
		if d.TenantID == tenantID && d.SerialNumber == serial {
			changed := false
			if name != "" && d.Name != name {
				d.Name = name
				changed = true
			}
			if modelName != "" && d.Model != modelName {
				d.Model = modelName
				changed = true
			}
			if siteID != nil {
				d.SiteID = siteID
				changed = true
			}
			if changed {
				d.UpdatedAt = time.Now().UTC()
				m.devices[d.ID] = d
			}
			return d, nil
		}
	}
	now := time.Now().UTC()
	d := model.Device{ID: uuid.New(), TenantID: tenantID, SiteID: siteID, SerialNumber: serial, Name: name, Model: modelName, CreatedAt: now, UpdatedAt: now}
	m.devices[d.ID] = d
	return d, nil
}

func (m *Memory) ListDevices(_ context.Context, tenantID uuid.UUID) ([]model.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Device{}
	for _, d := range m.devices {
		if d.TenantID == tenantID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *Memory) AcceptCompleteRecording(_ context.Context, rec model.Recording, objects []model.RecordingObject, maxAttempts int) (model.Recording, model.IngestJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[rec.TenantID]; !ok {
		return model.Recording{}, model.IngestJob{}, false, ErrTenantMissing
	}
	for _, existing := range m.recordings {
		if existing.TenantID == rec.TenantID && existing.ContainerID == rec.ContainerID {
			job, ok := m.jobByRecording(existing.TenantID, existing.ID)
			if !ok {
				return existing, model.IngestJob{}, false, ErrNotFound
			}
			job.Steps = m.stepsFor(job.ID)
			return existing, job, false, nil
		}
	}
	now := time.Now().UTC()
	if rec.ID == uuid.Nil {
		rec.ID = uuid.New()
	}
	if rec.Status == "" {
		rec.Status = model.RecordingPending
	}
	rec.CreatedAt = now
	rec.UpdatedAt = now
	m.recordings[rec.ID] = rec
	for _, o := range objects {
		if o.ID == uuid.Nil {
			o.ID = uuid.New()
		}
		o.TenantID = rec.TenantID
		o.RecordingID = rec.ID
		o.CreatedAt = now
		m.objects[o.ID] = o
	}
	if maxAttempts < 1 {
		maxAttempts = 8
	}
	job := model.IngestJob{
		ID:          uuid.New(),
		TenantID:    rec.TenantID,
		RecordingID: rec.ID,
		Status:      model.JobPending,
		CurrentStep: model.StepVerifyObjects,
		MaxAttempts: maxAttempts,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	m.jobs[job.ID] = job
	for _, st := range model.NewPipelineSteps(rec.TenantID, job.ID, now) {
		m.steps[st.ID] = st
	}
	job.Steps = m.stepsFor(job.ID)
	return rec, job, true, nil
}

func (m *Memory) GetRecording(_ context.Context, tenantID, id uuid.UUID) (model.Recording, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recordings[id]
	if !ok || r.TenantID != tenantID {
		return model.Recording{}, ErrNotFound
	}
	return r, nil
}

func (m *Memory) ListRecordings(_ context.Context, tenantID uuid.UUID) ([]model.Recording, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Recording{}
	for _, r := range m.recordings {
		if r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *Memory) UpdateRecording(_ context.Context, rec model.Recording) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.recordings[rec.ID]
	if !ok || existing.TenantID != rec.TenantID {
		return ErrNotFound
	}
	rec.UpdatedAt = time.Now().UTC()
	m.recordings[rec.ID] = rec
	return nil
}

func (m *Memory) ListRecordingObjects(_ context.Context, tenantID, recordingID uuid.UUID) ([]model.RecordingObject, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.RecordingObject{}
	for _, o := range m.objects {
		if o.TenantID == tenantID && o.RecordingID == recordingID {
			out = append(out, o)
		}
	}
	return out, nil
}

func (m *Memory) AddRecordingObject(_ context.Context, obj model.RecordingObject) (model.RecordingObject, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.objects {
		if o.TenantID == obj.TenantID && o.RecordingID == obj.RecordingID && o.ObjectKey == obj.ObjectKey {
			return o, nil
		}
	}
	if obj.ID == uuid.Nil {
		obj.ID = uuid.New()
	}
	obj.CreatedAt = time.Now().UTC()
	m.objects[obj.ID] = obj
	return obj, nil
}

func (m *Memory) GetJob(_ context.Context, tenantID, id uuid.UUID) (model.IngestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok || j.TenantID != tenantID {
		return model.IngestJob{}, ErrNotFound
	}
	j.Steps = m.stepsFor(j.ID)
	return j, nil
}

func (m *Memory) ListJobs(_ context.Context, tenantID uuid.UUID) ([]model.IngestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.IngestJob{}
	for _, j := range m.jobs {
		if j.TenantID == tenantID {
			j.Steps = m.stepsFor(j.ID)
			out = append(out, j)
		}
	}
	return out, nil
}

func (m *Memory) ListJobSteps(_ context.Context, tenantID, jobID uuid.UUID) ([]model.IngestJobStep, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[jobID]; !ok || j.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return m.stepsFor(jobID), nil
}

func (m *Memory) ClaimNextJob(_ context.Context, workerID string, now time.Time) (model.IngestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var chosen *model.IngestJob
	for id, j := range m.jobs {
		if !claimable(j, now) {
			continue
		}
		if chosen == nil || j.CreatedAt.Before(chosen.CreatedAt) {
			jj := j
			jj.ID = id
			chosen = &jj
		}
	}
	if chosen == nil {
		return model.IngestJob{}, ErrNoJob
	}
	j := *chosen
	j.Status = model.JobRunning
	j.Attempts++
	j.LockedBy = workerID
	t := now
	j.LockedAt = &t
	j.UpdatedAt = now
	m.jobs[j.ID] = j
	j.Steps = m.stepsFor(j.ID)
	return j, nil
}

func (m *Memory) SaveJob(_ context.Context, job model.IngestJob, steps []model.IngestJobStep) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[job.ID]; !ok {
		return ErrNotFound
	}
	job.UpdatedAt = time.Now().UTC()
	m.jobs[job.ID] = job
	for _, st := range steps {
		m.steps[st.ID] = st
	}
	return nil
}

func (m *Memory) RecoverStaleJobs(_ context.Context, staleAfter time.Duration, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, j := range m.jobs {
		if j.Status != model.JobRunning || j.LockedAt == nil {
			continue
		}
		if now.Sub(*j.LockedAt) < staleAfter {
			continue
		}
		j.Status = model.JobRetrying
		j.LockedAt = nil
		j.LockedBy = ""
		j.LastError = "recovered stale lock after process restart"
		j.UpdatedAt = now
		m.jobs[id] = j
		n++
	}
	return n, nil
}

func (m *Memory) UpsertExternalID(_ context.Context, ext model.ExternalID) (model.ExternalID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for id, e := range m.externals {
		if e.TenantID == ext.TenantID && e.RecordingID == ext.RecordingID && e.Provider == ext.Provider && e.Kind == ext.Kind {
			e.ExternalID = ext.ExternalID
			e.UpdatedAt = now
			m.externals[id] = e
			return e, nil
		}
	}
	if ext.ID == uuid.Nil {
		ext.ID = uuid.New()
	}
	ext.CreatedAt = now
	ext.UpdatedAt = now
	m.externals[ext.ID] = ext
	return ext, nil
}

func (m *Memory) ListExternalIDs(_ context.Context, tenantID, recordingID uuid.UUID) ([]model.ExternalID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.ExternalID{}
	for _, e := range m.externals {
		if e.TenantID == tenantID && e.RecordingID == recordingID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Memory) jobByRecording(tenantID, recordingID uuid.UUID) (model.IngestJob, bool) {
	for _, j := range m.jobs {
		if j.TenantID == tenantID && j.RecordingID == recordingID {
			return j, true
		}
	}
	return model.IngestJob{}, false
}

func (m *Memory) stepsFor(jobID uuid.UUID) []model.IngestJobStep {
	out := make([]model.IngestJobStep, 0, len(model.Pipeline))
	byName := map[string]model.IngestJobStep{}
	for _, s := range m.steps {
		if s.JobID == jobID {
			byName[s.Step] = s
		}
	}
	for _, name := range model.Pipeline {
		if s, ok := byName[name]; ok {
			out = append(out, s)
		}
	}
	return out
}

func claimable(j model.IngestJob, now time.Time) bool {
	switch j.Status {
	case model.JobPending:
		return true
	case model.JobRetrying:
		return j.NextRetryAt == nil || !j.NextRetryAt.After(now)
	default:
		return false
	}
}

func RequireTenantID(tenantID uuid.UUID) error {
	if tenantID == uuid.Nil {
		return ErrTenantMissing
	}
	return nil
}

func NormalizeSlug(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
