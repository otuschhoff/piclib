CREATE TABLE scan_settings (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    workers INTEGER NOT NULL DEFAULT 4 CHECK(workers BETWEEN 1 AND 16),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
INSERT INTO scan_settings(singleton) VALUES(1);
