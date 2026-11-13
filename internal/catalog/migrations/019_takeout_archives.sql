CREATE TABLE archive_sessions (
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 principal_id INTEGER NOT NULL REFERENCES principals(id),
 principal_revision INTEGER NOT NULL CHECK(principal_revision>0),
 expected_parts INTEGER NOT NULL CHECK(expected_parts BETWEEN 1 AND 16),
 state TEXT NOT NULL CHECK(state IN ('initializing','incomplete','uploading','uploaded','extracting','failed','ready','discarding','discarded')),
 revision INTEGER NOT NULL DEFAULT 1,
 stage TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(stage)),
 expanded TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(expanded)),
 root_id INTEGER UNIQUE REFERENCES roots(id),
 evidence TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(evidence)),
 error TEXT NOT NULL DEFAULT '',
 created_ns INTEGER NOT NULL,
 updated_ns INTEGER NOT NULL
) STRICT;
CREATE INDEX archive_owner_state ON archive_sessions(principal_id,state);
CREATE TABLE archive_parts (
 archive_id TEXT NOT NULL REFERENCES archive_sessions(id),
 number INTEGER NOT NULL CHECK(number BETWEEN 1 AND 16),
 state TEXT NOT NULL CHECK(state IN ('creating','writing','complete')),
 bytes INTEGER NOT NULL DEFAULT 0 CHECK(bytes BETWEEN 0 AND 67108864),
 signature TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(signature)),
 sha256 TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(archive_id,number)
) STRICT;
CREATE TRIGGER archive_not_managed BEFORE UPDATE OF kind ON roots
WHEN NEW.kind='managed' AND EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=NEW.id)
BEGIN SELECT RAISE(ABORT,'private archive stage cannot become managed'); END;
CREATE TRIGGER archive_no_write_grant_insert BEFORE INSERT ON write_authorities
WHEN NEW.active=1 AND EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=NEW.root_id)
BEGIN SELECT RAISE(ABORT,'private archive stage is read only'); END;
CREATE TRIGGER archive_no_write_grant_update BEFORE UPDATE ON write_authorities
WHEN NEW.active=1 AND EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=NEW.root_id)
BEGIN SELECT RAISE(ABORT,'private archive stage is read only'); END;
CREATE TRIGGER archive_no_reactivation BEFORE UPDATE OF active ON authorized_roots
WHEN NEW.active=1 AND EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=NEW.root_id AND state!='ready')
BEGIN SELECT RAISE(ABORT,'private archive stage is not ready'); END;
