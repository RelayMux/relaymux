CREATE TABLE public_status_maintenance (
    id TEXT PRIMARY KEY,
    site TEXT NOT NULL,
    component TEXT NOT NULL,
    starts_at BIGINT NOT NULL,
    ends_at BIGINT NOT NULL CHECK (ends_at > starts_at),
    message TEXT NOT NULL
);
CREATE INDEX idx_status_maintenance_site ON public_status_maintenance (site, starts_at, ends_at);
