-- HQ companion schema for the ACAP ingest slice.
-- The in-memory store used by tests enforces the same alert primary key.

CREATE TABLE tenants (
    tenant_id text PRIMARY KEY,
    name text NOT NULL
);

CREATE TABLE sites (
    tenant_id text NOT NULL REFERENCES tenants (tenant_id),
    site_id text NOT NULL,
    name text NOT NULL,
    PRIMARY KEY (tenant_id, site_id)
);

CREATE TABLE cameras (
    tenant_id text NOT NULL,
    site_id text NOT NULL,
    camera_id text NOT NULL,
    firmware text,
    mosaic_url text,
    detail_url text,
    last_heartbeat timestamptz,
    stale boolean NOT NULL DEFAULT false,
    oa_active boolean NOT NULL DEFAULT false,
    queue_depth integer NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, site_id, camera_id),
    FOREIGN KEY (tenant_id, site_id) REFERENCES sites (tenant_id, site_id)
);

CREATE TABLE alerts (
    tenant_id text NOT NULL,
    site_id text NOT NULL,
    camera_id text NOT NULL,
    local_alert_id text NOT NULL,
    class text,
    zone text,
    camera_time timestamptz,
    mono_offset_ms bigint NOT NULL DEFAULT 0,
    clip_status text NOT NULL DEFAULT 'pending',
    object_key text,
    bytes bigint,
    sha256 text,
    pre_roll_ms bigint,
    post_roll_ms bigint,
    reason text,
    PRIMARY KEY (tenant_id, site_id, camera_id, local_alert_id)
);

CREATE TABLE faults (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL,
    site_id text NOT NULL,
    camera_id text NOT NULL,
    code text NOT NULL,
    detail text,
    at timestamptz NOT NULL
);

CREATE TABLE desired_state (
    tenant_id text NOT NULL,
    site_id text NOT NULL,
    camera_id text NOT NULL,
    document jsonb NOT NULL,
    PRIMARY KEY (tenant_id, site_id, camera_id)
);

CREATE TABLE upload_tickets (
    token text PRIMARY KEY,
    tenant_id text NOT NULL,
    site_id text NOT NULL,
    camera_id text NOT NULL,
    local_alert_id text NOT NULL,
    expires_at timestamptz NOT NULL
);
