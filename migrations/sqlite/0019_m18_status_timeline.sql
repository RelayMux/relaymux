CREATE TABLE public_status_requests (
    request_id TEXT PRIMARY KEY,
    site TEXT NOT NULL,
    model_id TEXT NOT NULL,
    admitted_at BIGINT NOT NULL,
    unavailable BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX idx_public_status_requests_window ON public_status_requests (site, admitted_at);

CREATE TABLE public_status_snapshots (
    site TEXT PRIMARY KEY,
    minute BIGINT NOT NULL,
    snapshot_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE public_status_components (
    site TEXT NOT NULL,
    component TEXT NOT NULL,
    progress_json TEXT NOT NULL,
    PRIMARY KEY (site, component)
);

CREATE TABLE public_status_buckets (
    site TEXT NOT NULL,
    component TEXT NOT NULL,
    starts_at BIGINT NOT NULL,
    rank INTEGER NOT NULL,
    state TEXT NOT NULL,
    covered INTEGER NOT NULL,
    impact INTEGER NOT NULL,
    PRIMARY KEY (site, component, starts_at)
);

CREATE TABLE public_status_incidents (
    id TEXT PRIMARY KEY,
    site TEXT NOT NULL,
    component TEXT NOT NULL,
    state TEXT NOT NULL,
    starts_at BIGINT NOT NULL,
    ends_at BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX idx_public_status_incidents_site ON public_status_incidents (site, starts_at);
