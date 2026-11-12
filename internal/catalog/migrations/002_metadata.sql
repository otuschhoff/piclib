CREATE TABLE metadata_values (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    version_id INTEGER,
    representation_id INTEGER,
    field TEXT NOT NULL CHECK (length(field) BETWEEN 1 AND 256),
    value_json TEXT NOT NULL CHECK (json_valid(value_json)),
    source_kind TEXT NOT NULL CHECK (
        source_kind IN ('user', 'sidecar', 'source_catalog', 'embedded', 'inferred', 'filesystem')
    ),
    source_ref TEXT NOT NULL CHECK (length(source_ref) > 0),
    source_revision TEXT NOT NULL CHECK (length(source_revision) > 0),
    confidence REAL CHECK (confidence BETWEEN 0.0 AND 1.0),
    accepted INTEGER NOT NULL CHECK (accepted IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    CHECK (representation_id IS NULL OR version_id IS NOT NULL),
    FOREIGN KEY (photo_id, version_id) REFERENCES photo_versions(photo_id, id),
    FOREIGN KEY (version_id, representation_id) REFERENCES representations(version_id, id)
) STRICT;
CREATE INDEX metadata_subject_field ON metadata_values(photo_id, version_id, representation_id, field, id);
