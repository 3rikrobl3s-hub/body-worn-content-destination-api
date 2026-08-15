-- Video intelligence catalog. Every row is scoped by tenant_id.

CREATE TABLE tenants (
    tenant_id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE sites (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    external_id TEXT NOT NULL,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, external_id)
);

CREATE TABLE devices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    site_id UUID REFERENCES sites (id) ON DELETE SET NULL,
    serial_number TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, serial_number)
);

CREATE TABLE recordings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    site_id UUID REFERENCES sites (id) ON DELETE SET NULL,
    device_id UUID REFERENCES devices (id) ON DELETE SET NULL,
    container_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    container_type TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT,
    video_codec TEXT NOT NULL DEFAULT '',
    remux_object_key TEXT NOT NULL DEFAULT '',
    thumbnail_object_key TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, container_id)
);

CREATE TABLE recording_objects (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    object_key TEXT NOT NULL,
    checksum TEXT NOT NULL DEFAULT '',
    size_bytes BIGINT NOT NULL DEFAULT 0,
    kind TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, recording_id, object_key)
);

CREATE TABLE ingest_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'pending',
    current_step TEXT NOT NULL DEFAULT 'verify_objects',
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 8,
    last_error TEXT NOT NULL DEFAULT '',
    next_retry_at TIMESTAMPTZ,
    locked_at TIMESTAMPTZ,
    locked_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, recording_id)
);

CREATE TABLE ingest_job_steps (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    job_id UUID NOT NULL REFERENCES ingest_jobs (id) ON DELETE CASCADE,
    step TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    detail TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    UNIQUE (tenant_id, job_id, step)
);

CREATE TABLE external_ids (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (tenant_id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    external_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, recording_id, provider, kind)
);

CREATE INDEX idx_sites_tenant ON sites (tenant_id);
CREATE INDEX idx_devices_tenant ON devices (tenant_id);
CREATE INDEX idx_recordings_tenant ON recordings (tenant_id);
CREATE INDEX idx_recording_objects_tenant ON recording_objects (tenant_id);
CREATE INDEX idx_ingest_jobs_claim ON ingest_jobs (status, next_retry_at);
CREATE INDEX idx_ingest_jobs_tenant ON ingest_jobs (tenant_id);
CREATE INDEX idx_ingest_job_steps_job ON ingest_job_steps (tenant_id, job_id);
CREATE INDEX idx_external_ids_recording ON external_ids (tenant_id, recording_id);
