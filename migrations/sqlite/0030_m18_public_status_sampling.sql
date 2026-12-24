ALTER TABLE public_status_requests ADD COLUMN generation_ms BIGINT NOT NULL DEFAULT 0;
CREATE INDEX idx_public_status_request_model ON public_status_requests(site,model_id,admitted_at);
