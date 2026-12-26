-- How a download got into the queue: "manual", or "" when grabbed from an indexer.
ALTER TABLE downloads ADD COLUMN source TEXT NOT NULL DEFAULT '';
