CREATE TABLE scan_settings_expanded (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    workers INTEGER NOT NULL DEFAULT 4 CHECK(workers BETWEEN 1 AND 128),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
INSERT INTO scan_settings_expanded(singleton,workers,revision)
SELECT singleton,workers,revision FROM scan_settings;
DROP TABLE scan_settings;
ALTER TABLE scan_settings_expanded RENAME TO scan_settings;
