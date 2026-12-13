ALTER TABLE operation_entries ADD COLUMN purged_at INTEGER NOT NULL DEFAULT 0 CHECK(purged_at>=0);
ALTER TABLE operation_entries ADD COLUMN purge_mode TEXT NOT NULL DEFAULT '' CHECK(purge_mode IN ('','trash','unlink'));
ALTER TABLE operation_entries ADD COLUMN purge_operation_id TEXT NOT NULL DEFAULT '';

CREATE TABLE recovery_purges (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    request_hash TEXT NOT NULL,
    mode TEXT NOT NULL CHECK(mode IN ('trash','unlink')),
    reclaimed_bytes INTEGER NOT NULL DEFAULT 0 CHECK(reclaimed_bytes>=0),
    purged_count INTEGER NOT NULL DEFAULT 0 CHECK(purged_count>=0),
    failed_count INTEGER NOT NULL DEFAULT 0 CHECK(failed_count>=0),
    result_json TEXT NOT NULL CHECK(json_valid(result_json)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
