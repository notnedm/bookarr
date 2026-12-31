-- IRC sources (§23) and the download client an indexer requires.
-- NULL download_client_id: any enabled client of the release's protocol.
ALTER TABLE indexers ADD COLUMN download_client_id INTEGER REFERENCES download_clients(id) ON DELETE SET NULL;
-- JSON model.IRCSource for kind 'irc'; '' for every other kind.
ALTER TABLE indexers ADD COLUMN irc TEXT NOT NULL DEFAULT '';
