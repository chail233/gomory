ALTER TABLE edge
ADD COLUMN weight REAL NOT NULL DEFAULT 0.5
    CHECK (weight BETWEEN 0 AND 1);

ALTER TABLE edge ADD COLUMN weight_updated_at INTEGER NOT NULL DEFAULT 0;
UPDATE edge SET weight_updated_at = unixepoch();
