ALTER TABLE providers ADD COLUMN outbound_profile_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE providers ADD COLUMN auth_config_enc TEXT NOT NULL DEFAULT '';
