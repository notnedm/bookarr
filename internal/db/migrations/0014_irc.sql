-- IRC sources (§23) and the download client an indexer requires.
-- NULL download_client_id: any enabled client of the release's protocol.
-- Deliberately no foreign key: a deleted client must keep being required, not
-- turn into "any". Client ids are AUTOINCREMENT, so none is reused.
ALTER TABLE indexers ADD COLUMN download_client_id INTEGER;
-- What a queued download waits for, such as its place in an IRC bot's queue.
ALTER TABLE downloads ADD COLUMN message TEXT NOT NULL DEFAULT '';
-- JSON model.IRCSource for kind 'irc'; '' for every other kind.
ALTER TABLE indexers ADD COLUMN irc TEXT NOT NULL DEFAULT '';
