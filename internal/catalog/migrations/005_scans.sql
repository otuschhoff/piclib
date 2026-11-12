CREATE TABLE scan_runs (
    job_id INTEGER PRIMARY KEY REFERENCES jobs(id),
    root_id INTEGER NOT NULL REFERENCES authorized_roots(root_id),
    root_revision INTEGER NOT NULL CHECK(root_revision>0),
    force_hash INTEGER NOT NULL CHECK(force_hash IN (0,1)),
    epoch INTEGER NOT NULL DEFAULT 0 CHECK(epoch>=0),
    state TEXT NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','inventory','processing','reconciling','completed','completed_with_errors','failed','interrupted','cancelled')),
    inventory_complete INTEGER NOT NULL DEFAULT 0 CHECK(inventory_complete IN (0,1)),
    error_code TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
CREATE UNIQUE INDEX scan_active_root ON scan_runs(root_id) WHERE state IN ('queued','inventory','processing','reconciling');
CREATE TABLE scan_entries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id INTEGER NOT NULL REFERENCES scan_runs(job_id),
    relative_path TEXT NOT NULL,
    path_key TEXT NOT NULL,
    epoch INTEGER NOT NULL CHECK(epoch>0),
    kind TEXT NOT NULL CHECK(kind IN ('image','sidecar','ignored','unsupported','apple')),
    state TEXT NOT NULL CHECK(state IN ('pending','ready','cataloged','unchanged','review','failed','ignored')),
    signature TEXT NOT NULL CHECK(json_valid(signature)),
    sha256 TEXT NOT NULL DEFAULT '' CHECK(sha256='' OR (length(sha256)=64 AND sha256 NOT GLOB '*[^0-9a-f]*')),
    extraction TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(extraction) AND length(extraction)<=3145728),
    error_code TEXT NOT NULL DEFAULT '',
    file_id INTEGER REFERENCES file_instances(id),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 3),
    UNIQUE(job_id,relative_path)
) STRICT;
CREATE INDEX scan_entry_page ON scan_entries(job_id,epoch,id);
CREATE INDEX scan_entry_state ON scan_entries(job_id,epoch,state,id);
CREATE INDEX scan_entry_path ON scan_entries(job_id,epoch,path_key);
CREATE INDEX scan_entry_hash ON scan_entries(job_id,epoch,sha256);
CREATE INDEX scan_entry_identity ON scan_entries(job_id,epoch,json_extract(signature,'$.Identity.Device'),json_extract(signature,'$.Identity.Inode'),json_extract(signature,'$.Birth'));
CREATE TABLE file_observations (
    file_id INTEGER PRIMARY KEY REFERENCES file_instances(id),
    device TEXT NOT NULL,
    inode TEXT NOT NULL,
    birth TEXT NOT NULL,
    signature TEXT NOT NULL CHECK(json_valid(signature)),
    sha256 TEXT NOT NULL CHECK(length(sha256)=64 AND sha256 NOT GLOB '*[^0-9a-f]*'),
    pipeline TEXT NOT NULL,
    extraction TEXT NOT NULL CHECK(json_valid(extraction) AND length(extraction)<=3145728)
) STRICT;
CREATE INDEX observation_identity ON file_observations(device,inode,birth);
CREATE INDEX observation_hash ON file_observations(sha256);
CREATE TABLE scan_absent (
    job_id INTEGER NOT NULL REFERENCES scan_runs(job_id),
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    PRIMARY KEY(job_id,file_id)
) STRICT;
CREATE TABLE scan_decisions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    entry_id INTEGER NOT NULL REFERENCES scan_entries(id),
    action TEXT NOT NULL,
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    evidence TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE TABLE thumbnail_cache (
    cache_key TEXT PRIMARY KEY CHECK(length(cache_key)=64 AND cache_key NOT GLOB '*[^0-9a-f]*'),
    jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 2097152),
    provenance TEXT NOT NULL CHECK(json_valid(provenance)),
    accessed_ns INTEGER NOT NULL
) STRICT;
