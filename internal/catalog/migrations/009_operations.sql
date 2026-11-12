CREATE TABLE write_authorities (
    root_id INTEGER PRIMARY KEY REFERENCES authorized_roots(root_id),
    root_revision INTEGER NOT NULL,
    active INTEGER NOT NULL CHECK(active IN (0,1))
) STRICT;
CREATE TABLE operations (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    request_hash TEXT NOT NULL,
    job_id INTEGER UNIQUE REFERENCES jobs(id),
    mode TEXT NOT NULL CHECK(mode IN ('copy','move','undo')),
    state TEXT NOT NULL DEFAULT 'queued',
    plan TEXT NOT NULL CHECK(json_valid(plan)),
    error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE TABLE operation_entries (
    operation_id TEXT NOT NULL REFERENCES operations(id),
    ordinal INTEGER NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending',
    temporary TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(temporary)),
    published TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(published)),
    recovered TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(recovered)),
    undo_signature TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(undo_signature)),
    recovered_at INTEGER NOT NULL DEFAULT 0,
    undo_at INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(operation_id,ordinal)
) STRICT;
CREATE TABLE mutation_locks (
    root_id INTEGER NOT NULL REFERENCES roots(id),
    path_key TEXT NOT NULL,
    operation_id TEXT NOT NULL REFERENCES operations(id),
    PRIMARY KEY(root_id,path_key)
) STRICT;
CREATE INDEX mutation_operation ON mutation_locks(operation_id);
CREATE TABLE upload_sessions (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    name TEXT NOT NULL,
    bytes INTEGER NOT NULL CHECK(bytes>0 AND bytes<=8589934592),
    sha256 TEXT NOT NULL CHECK(length(sha256)=64),
    offset INTEGER NOT NULL DEFAULT 0 CHECK(offset>=0 AND offset<=bytes),
    state TEXT NOT NULL DEFAULT 'receiving' CHECK(state IN ('receiving','complete','expired')),
    expires INTEGER NOT NULL,
    signature TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(signature))
) STRICT;
CREATE TABLE import_previews (
    id TEXT PRIMARY KEY,
    request_hash TEXT NOT NULL,
    plan TEXT NOT NULL CHECK(json_valid(plan)),
    catalog_revision INTEGER NOT NULL,
    expires INTEGER NOT NULL
) STRICT;
