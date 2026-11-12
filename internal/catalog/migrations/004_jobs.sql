CREATE TABLE authorized_roots (
    root_id INTEGER PRIMARY KEY REFERENCES roots(id),
    device TEXT NOT NULL,
    inode TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
    active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1))
) STRICT;

CREATE TABLE jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK(id > 0),
    request_key TEXT NOT NULL UNIQUE,
    intent TEXT NOT NULL,
    kind TEXT NOT NULL,
    pool TEXT NOT NULL CHECK(pool IN ('io','raw','metadata','inference')),
    root_id INTEGER NOT NULL REFERENCES authorized_roots(root_id),
    root_revision INTEGER NOT NULL CHECK(root_revision > 0),
    state TEXT NOT NULL CHECK(state IN ('queued','running','cancel_requested','cancelled','completed','completed_with_errors','failed','interrupted')),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
    created_ns INTEGER NOT NULL,
    updated_ns INTEGER NOT NULL
) STRICT;

CREATE TABLE job_items (
    job_id INTEGER NOT NULL REFERENCES jobs(id),
    ordinal INTEGER NOT NULL CHECK(ordinal BETWEEN 1 AND 200),
    relative_path TEXT NOT NULL,
    signature TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('pending','running','completed','failed','cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 3),
    retry_ns INTEGER NOT NULL DEFAULT 0,
    lease TEXT NOT NULL DEFAULT '',
    bytes_done INTEGER NOT NULL DEFAULT 0 CHECK(bytes_done >= 0),
    sha256 TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT '',
    retryable INTEGER NOT NULL DEFAULT 0 CHECK(retryable IN (0,1)),
    PRIMARY KEY(job_id,ordinal),
    UNIQUE(job_id,relative_path),
    CHECK((state='running' AND length(lease)=32) OR (state!='running' AND lease='')),
    CHECK((state='completed' AND length(sha256)=64 AND sha256 NOT GLOB '*[^0-9a-f]*' AND error_code='') OR (state!='completed' AND sha256=''))
) STRICT;
CREATE INDEX jobs_active_pool ON jobs(pool,state,id);
CREATE INDEX job_items_ready ON job_items(state,retry_ns,job_id,ordinal);
