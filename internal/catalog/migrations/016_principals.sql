CREATE TABLE principals (
    id INTEGER PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK(role IN ('owner','editor','viewer')),
    disabled INTEGER NOT NULL DEFAULT 0 CHECK(disabled IN (0,1)),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    password_hash TEXT NOT NULL DEFAULT '',
    CHECK((id=1 AND username='owner' AND role='owner' AND disabled=0) OR (id!=1 AND role!='owner'))
) STRICT;
INSERT INTO principals(id,username,role,password_hash)
SELECT 1,'owner','owner',password_hash FROM owner_credentials WHERE singleton=1;
CREATE TRIGGER owner_principal_password AFTER UPDATE OF password_hash ON owner_credentials
BEGIN
    UPDATE principals SET password_hash=new.password_hash,revision=revision+1 WHERE id=1;
END;
CREATE TABLE resource_actors (
    kind TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    PRIMARY KEY(kind,resource_id)
) STRICT;
CREATE TABLE job_actors (
    job_id INTEGER PRIMARY KEY REFERENCES jobs(id),
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    principal_revision INTEGER NOT NULL,
    capability TEXT NOT NULL,
    action TEXT NOT NULL
) STRICT;
CREATE TABLE actor_audit (
    id INTEGER PRIMARY KEY,
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    action TEXT NOT NULL,
    catalog_revision INTEGER NOT NULL,
    created_ns INTEGER NOT NULL
) STRICT;
CREATE INDEX actor_resources ON resource_actors(actor_id,kind);
CREATE INDEX actor_jobs ON job_actors(actor_id,job_id);
CREATE TABLE principal_worker_claims (
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    pool TEXT NOT NULL,
    last_ns INTEGER NOT NULL,
    PRIMARY KEY(actor_id,pool)
) STRICT;
