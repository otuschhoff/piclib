CREATE TABLE root_preferences (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    managed_root INTEGER REFERENCES roots(id)
) STRICT;
INSERT INTO root_preferences(singleton) VALUES(1);

ALTER TABLE roots ADD COLUMN forgotten INTEGER NOT NULL DEFAULT 0 CHECK(forgotten IN (0,1));

-- Older read grants and write consent did not distinguish discovery from import.
UPDATE authorized_roots SET revision=revision+1
WHERE root_id IN (SELECT root_id FROM write_authorities WHERE active=1)
  AND root_id IN (SELECT id FROM roots WHERE kind='reference');
UPDATE write_authorities SET active=0
WHERE root_id IN (SELECT id FROM roots WHERE kind='reference');
