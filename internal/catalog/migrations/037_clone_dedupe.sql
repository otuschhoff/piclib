CREATE TABLE clone_dedupes (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    request_hash TEXT NOT NULL,
    reclaimed_bytes INTEGER NOT NULL DEFAULT 0 CHECK(reclaimed_bytes>=0),
    cloned_count INTEGER NOT NULL DEFAULT 0 CHECK(cloned_count>=0),
    failed_count INTEGER NOT NULL DEFAULT 0 CHECK(failed_count>=0),
    result_json TEXT NOT NULL CHECK(json_valid(result_json)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
