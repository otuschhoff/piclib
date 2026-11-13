CREATE TABLE collection_scopes (
 id TEXT PRIMARY KEY,
 root_id INTEGER NOT NULL REFERENCES roots(id),
 relative_path TEXT NOT NULL,
 path_key TEXT NOT NULL,
 type TEXT NOT NULL,
 namespace TEXT NOT NULL,
 classifier TEXT NOT NULL,
 evidence TEXT NOT NULL,
 fingerprint TEXT NOT NULL,
 reviewed_fingerprint TEXT NOT NULL DEFAULT '',
 root_revision INTEGER NOT NULL,
 scan_job INTEGER NOT NULL REFERENCES jobs(id),
 scan_epoch INTEGER NOT NULL,
 state TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1,
 preview_snapshot TEXT NOT NULL DEFAULT '',
 preview_manifest TEXT NOT NULL DEFAULT '',
 preview_report TEXT NOT NULL DEFAULT '',
 preview_checks TEXT NOT NULL DEFAULT '[]',
 preview_selection TEXT NOT NULL DEFAULT '[]',
 preview_mode TEXT NOT NULL DEFAULT '',
 UNIQUE(root_id,path_key)
) STRICT;
CREATE INDEX collection_scopes_root ON collection_scopes(root_id,relative_path);
ALTER TABLE scan_runs ADD COLUMN collection_id TEXT NOT NULL DEFAULT '';
ALTER TABLE scan_runs ADD COLUMN collection_path TEXT NOT NULL DEFAULT '';
ALTER TABLE scan_runs ADD COLUMN classification_only INTEGER NOT NULL DEFAULT 0 CHECK(classification_only IN (0,1));
