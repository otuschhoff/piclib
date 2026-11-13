CREATE TABLE remote_policy (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    max_age_seconds INTEGER NOT NULL DEFAULT 2592000 CHECK(max_age_seconds BETWEEN 3600 AND 7776000),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
INSERT INTO remote_policy(singleton) VALUES(1);
CREATE TABLE remote_keys (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    authentication BLOB NOT NULL CHECK(length(authentication)=32),
    encryption BLOB NOT NULL CHECK(length(encryption)=32)
) STRICT;
CREATE TABLE access_tokens (
    id TEXT PRIMARY KEY,
    principal_id INTEGER NOT NULL REFERENCES principals(id),
    principal_revision INTEGER NOT NULL CHECK(principal_revision>0),
    role TEXT NOT NULL CHECK(role IN ('owner','editor','viewer')),
    scope TEXT NOT NULL CHECK(scope IN ('enroll','api')),
    label TEXT NOT NULL,
    verifier TEXT NOT NULL UNIQUE CHECK(length(verifier)=64),
    created_at INTEGER NOT NULL CHECK(created_at>=0),
    expires_at INTEGER NOT NULL CHECK(expires_at>created_at),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    revoked INTEGER NOT NULL DEFAULT 0 CHECK(revoked IN (0,1))
) STRICT;
CREATE TABLE remote_sessions (
    id TEXT PRIMARY KEY,
    principal_id INTEGER NOT NULL REFERENCES principals(id),
    principal_revision INTEGER NOT NULL CHECK(principal_revision>0),
    role TEXT NOT NULL CHECK(role IN ('owner','editor','viewer')),
    token_id TEXT REFERENCES access_tokens(id),
    token_revision INTEGER NOT NULL,
    origin TEXT NOT NULL,
    label TEXT NOT NULL,
    verifier TEXT NOT NULL UNIQUE CHECK(length(verifier)=64),
    created_at INTEGER NOT NULL CHECK(created_at>=0),
    expires_at INTEGER NOT NULL CHECK(expires_at>created_at),
    last_seen INTEGER NOT NULL CHECK(last_seen>=created_at)
) STRICT;
CREATE INDEX remote_sessions_principal ON remote_sessions(principal_id);
CREATE INDEX remote_sessions_token ON remote_sessions(token_id);
