-- The release's page on its indexer (§20.4). Download links are never stored.
ALTER TABLE downloads ADD COLUMN info_url TEXT NOT NULL DEFAULT '';
ALTER TABLE blocklist ADD COLUMN info_url TEXT NOT NULL DEFAULT '';
