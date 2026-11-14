CREATE TABLE statistics_clock (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    revision INTEGER NOT NULL DEFAULT 1
) STRICT;
INSERT INTO statistics_clock(singleton) VALUES(1);
CREATE TRIGGER statistics_drive_insert AFTER INSERT ON drive_records BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_drive_update AFTER UPDATE ON drive_records BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_drive_delete AFTER DELETE ON drive_records BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_identity_insert AFTER INSERT ON drive_metadata_entities BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_identity_update AFTER UPDATE ON drive_metadata_entities BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_identity_delete AFTER DELETE ON drive_metadata_entities BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_thumbnail_insert AFTER INSERT ON thumbnail_cache BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_thumbnail_update AFTER UPDATE OF jpeg ON thumbnail_cache WHEN OLD.jpeg!=NEW.jpeg BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_thumbnail_delete AFTER DELETE ON thumbnail_cache BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_observation_insert AFTER INSERT ON file_observations BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_observation_update AFTER UPDATE OF signature,sha256 ON file_observations
WHEN OLD.signature!=NEW.signature OR OLD.sha256!=NEW.sha256 BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_observation_delete AFTER DELETE ON file_observations BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TABLE statistics_snapshot (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    generation INTEGER NOT NULL,
    catalog_revision INTEGER NOT NULL,
    sync_revision INTEGER NOT NULL,
    data TEXT NOT NULL CHECK(json_valid(data))
) STRICT;
CREATE TABLE statistics_files (
    file_id INTEGER PRIMARY KEY,
    photo_id INTEGER NOT NULL,
    year TEXT NOT NULL,
    categories INTEGER NOT NULL,
    unique_categories INTEGER NOT NULL,
    duplicate_keeper INTEGER NOT NULL CHECK(duplicate_keeper IN (0,1)),
    data TEXT NOT NULL CHECK(json_valid(data))
) STRICT;
CREATE INDEX statistics_files_year ON statistics_files(year,file_id);
CREATE TABLE statistics_rebuild (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    generation INTEGER NOT NULL DEFAULT 0,
    job_id TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'idle' CHECK(state IN ('idle','queued','running','completed','failed')),
    actor_id INTEGER REFERENCES principals(id),
    actor_revision INTEGER,
    error TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO statistics_rebuild(singleton) VALUES(1);
