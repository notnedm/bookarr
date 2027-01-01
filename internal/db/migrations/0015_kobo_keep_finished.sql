-- Whether a Kobo keeps the books its owner has finished reading.
ALTER TABLE kobo_devices ADD COLUMN keep_finished INTEGER NOT NULL DEFAULT 0;
