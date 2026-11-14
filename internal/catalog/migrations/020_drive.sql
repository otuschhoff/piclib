CREATE TABLE drive_records (
    kind TEXT NOT NULL CHECK(kind IN ('account','selection','plan')),
    id TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    data TEXT NOT NULL CHECK(json_valid(data)),
    updated_ns INTEGER NOT NULL,
    PRIMARY KEY(kind,id)
) WITHOUT ROWID;

CREATE TABLE drive_metadata_entities (
    namespace TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('comment','album','person','face','photo','version','representation')),
    remote_id TEXT NOT NULL,
    local_id TEXT NOT NULL,
    PRIMARY KEY(namespace,kind,remote_id),
    UNIQUE(namespace,kind,local_id)
) WITHOUT ROWID;
