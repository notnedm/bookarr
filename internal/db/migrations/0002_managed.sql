-- Rows provisioned from outside the UI: indexers synced from Prowlarr and
-- download clients / root folders declared through environment variables.
-- managed_by is '' (user-created), 'prowlarr' or 'env'.
ALTER TABLE indexers ADD COLUMN managed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE indexers ADD COLUMN prowlarr_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE download_clients ADD COLUMN managed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE root_folders ADD COLUMN managed_by TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX idx_indexers_prowlarr_id ON indexers(prowlarr_id) WHERE prowlarr_id > 0;

-- Usenet clients (SABnzbd) authenticate with an API key.
ALTER TABLE download_clients ADD COLUMN api_key TEXT NOT NULL DEFAULT '';
-- Stable identifier of an env-provisioned client: <ID> of BOOKARR__DOWNLOADCLIENTS__<ID>__*.
ALTER TABLE download_clients ADD COLUMN env_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_download_clients_env_key ON download_clients(env_key) WHERE env_key != '';
