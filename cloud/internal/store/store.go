package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/model"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrNoJob         = errors.New("no job")
	ErrTenantMissing = errors.New("tenant not found")
)

type Store interface {
	CreateTenant(ctx context.Context, t model.Tenant) (model.Tenant, error)
	GetTenant(ctx context.Context, id uuid.UUID) (model.Tenant, error)

	CreateSite(ctx context.Context, s model.Site) (model.Site, error)
	GetSite(ctx context.Context, tenantID, id uuid.UUID) (model.Site, error)
	UpsertSite(ctx context.Context, tenantID uuid.UUID, externalID, name string) (model.Site, error)
	ListSites(ctx context.Context, tenantID uuid.UUID) ([]model.Site, error)

	CreateDevice(ctx context.Context, d model.Device) (model.Device, error)
	GetDevice(ctx context.Context, tenantID, id uuid.UUID) (model.Device, error)
	UpsertDevice(ctx context.Context, tenantID uuid.UUID, siteID *uuid.UUID, serial, name, modelName string) (model.Device, error)
	ListDevices(ctx context.Context, tenantID uuid.UUID) ([]model.Device, error)

	AcceptCompleteRecording(ctx context.Context, rec model.Recording, objects []model.RecordingObject, maxAttempts int) (model.Recording, model.IngestJob, bool, error)
	GetRecording(ctx context.Context, tenantID, id uuid.UUID) (model.Recording, error)
	ListRecordings(ctx context.Context, tenantID uuid.UUID) ([]model.Recording, error)
	UpdateRecording(ctx context.Context, rec model.Recording) error
	ListRecordingObjects(ctx context.Context, tenantID, recordingID uuid.UUID) ([]model.RecordingObject, error)
	AddRecordingObject(ctx context.Context, obj model.RecordingObject) (model.RecordingObject, error)

	GetJob(ctx context.Context, tenantID, id uuid.UUID) (model.IngestJob, error)
	ListJobs(ctx context.Context, tenantID uuid.UUID) ([]model.IngestJob, error)
	ListJobSteps(ctx context.Context, tenantID, jobID uuid.UUID) ([]model.IngestJobStep, error)
	ClaimNextJob(ctx context.Context, workerID string, now time.Time) (model.IngestJob, error)
	SaveJob(ctx context.Context, job model.IngestJob, steps []model.IngestJobStep) error
	RecoverStaleJobs(ctx context.Context, staleAfter time.Duration, now time.Time) (int, error)

	UpsertExternalID(ctx context.Context, ext model.ExternalID) (model.ExternalID, error)
	ListExternalIDs(ctx context.Context, tenantID, recordingID uuid.UUID) ([]model.ExternalID, error)
}
