CREATE TABLE metadata_sync_baselines (
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    target TEXT NOT NULL,
    sha256 TEXT NOT NULL CHECK(length(sha256)=64),
    fields_json TEXT NOT NULL CHECK(json_valid(fields_json)),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY(file_id,target)
) STRICT;
ALTER TABLE operation_entries ADD COLUMN replacement_state TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(replacement_state));
ALTER TABLE operation_entries ADD COLUMN undo_replacement_state TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(undo_replacement_state));
