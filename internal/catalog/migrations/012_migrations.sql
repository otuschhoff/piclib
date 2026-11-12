CREATE TABLE migration_runs (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    library TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    manifest TEXT NOT NULL CHECK(json_valid(manifest)),
    plan TEXT NOT NULL CHECK(json_valid(plan)),
    state TEXT NOT NULL CHECK(state IN ('prepared','approved','completed','completed_with_gaps')),
    catalog_revision INTEGER NOT NULL,
    expires INTEGER NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE INDEX migration_source_runs ON migration_runs(library,created_at);
CREATE TABLE migration_objects (
    library TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('asset','version','resource','album')),
    source_id TEXT NOT NULL,
    parent TEXT NOT NULL DEFAULT '',
    photo_id INTEGER REFERENCES photos(id),
    version_id INTEGER REFERENCES photo_versions(id),
    representation_id INTEGER REFERENCES representations(id),
    file_id INTEGER REFERENCES file_instances(id),
    album_id INTEGER REFERENCES albums(id),
    sha256 TEXT NOT NULL DEFAULT '',
    resource_kind TEXT NOT NULL DEFAULT '',
    resource_role TEXT NOT NULL DEFAULT '',
    resource_format TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'reserved',
    PRIMARY KEY(library,kind,source_id)
) STRICT;
CREATE VIEW migration_visible_versions AS
SELECT v.* FROM photo_versions v WHERE NOT EXISTS (
    SELECT 1 FROM migration_objects o WHERE o.kind='version' AND o.version_id=v.id AND o.state='reserved'
);
CREATE VIEW migration_visible_representations AS
SELECT r.* FROM representations r WHERE NOT EXISTS (
    SELECT 1 FROM migration_objects o WHERE o.kind='resource' AND o.representation_id=r.id AND o.state='reserved'
);
CREATE INDEX migration_reserved_versions ON migration_objects(version_id) WHERE kind='version' AND state='reserved';
CREATE INDEX migration_reserved_representations ON migration_objects(representation_id) WHERE kind='resource' AND state='reserved';
CREATE TABLE migration_fields (
    library TEXT NOT NULL,
    kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    field TEXT NOT NULL,
    value TEXT NOT NULL CHECK(json_valid(value)),
    PRIMARY KEY(library,kind,source_id,field),
    FOREIGN KEY(library,kind,source_id) REFERENCES migration_objects(library,kind,source_id)
) STRICT;
CREATE TABLE migration_conflicts (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES migration_runs(id),
    kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    version_id INTEGER REFERENCES photo_versions(id),
    field TEXT NOT NULL,
    local_value TEXT NOT NULL CHECK(json_valid(local_value)),
    source_value TEXT NOT NULL CHECK(json_valid(source_value)),
    state TEXT NOT NULL DEFAULT 'unresolved' CHECK(state IN ('unresolved','keep_local','use_source')),
    revision INTEGER NOT NULL DEFAULT 1
) STRICT;
CREATE INDEX migration_conflict_run ON migration_conflicts(run_id,state);
CREATE TABLE migration_publications (
    library TEXT NOT NULL,
    source_id TEXT NOT NULL,
    root_id INTEGER NOT NULL REFERENCES roots(id),
    path TEXT NOT NULL,
    signature TEXT NOT NULL CHECK(json_valid(signature)),
    sha256 TEXT NOT NULL,
    PRIMARY KEY(library,source_id)
) STRICT;
CREATE TABLE migration_reports (
    run_id TEXT PRIMARY KEY REFERENCES migration_runs(id),
    report TEXT NOT NULL CHECK(json_valid(report))
) STRICT;
