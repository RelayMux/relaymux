ALTER TABLE usage_records ADD COLUMN session_source TEXT NOT NULL DEFAULT ''
  CHECK (session_source IN ('', 'explicit', 'fingerprint', 'random'));
