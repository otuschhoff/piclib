-- Stable label identities index existing scoped metadata; metadata_values remains
-- the assignment authority. Aliases retain imported spellings through renames.
CREATE TABLE tags (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK(id>0),
    label TEXT NOT NULL,
    normalized TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1)),
    merged_into INTEGER REFERENCES tags(id)
) STRICT;
CREATE UNIQUE INDEX tags_active_normalized ON tags(normalized) WHERE deleted=0;
CREATE TABLE tag_aliases (
    normalized TEXT PRIMARY KEY,
    tag_id INTEGER NOT NULL REFERENCES tags(id)
) STRICT;
CREATE INDEX tag_alias_identity ON tag_aliases(tag_id);
CREATE TABLE photo_tags (
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    tag_id INTEGER NOT NULL REFERENCES tags(id),
    metadata_id INTEGER NOT NULL REFERENCES metadata_values(id),
    PRIMARY KEY(photo_id,tag_id)
) STRICT;
CREATE INDEX tag_photos ON photo_tags(tag_id,photo_id);
CREATE TABLE tag_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK(id>0),
    tag_id INTEGER NOT NULL REFERENCES tags(id),
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    before_json TEXT NOT NULL CHECK(json_valid(before_json)),
    after_json TEXT NOT NULL CHECK(json_valid(after_json)),
    outcomes TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(outcomes)),
    restored INTEGER NOT NULL DEFAULT 0 CHECK(restored IN(0,1)),
    created_at TEXT NOT NULL DEFAULT(strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE INDEX tag_history_identity ON tag_history(tag_id,id);
CREATE TABLE tag_history_tags (
    history_id INTEGER NOT NULL REFERENCES tag_history(id),
    tag_id INTEGER NOT NULL REFERENCES tags(id),
    PRIMARY KEY(history_id,tag_id)
) STRICT;
CREATE INDEX tag_history_membership ON tag_history_tags(tag_id,history_id);
CREATE TRIGGER tag_history_clock_insert AFTER INSERT ON tag_history BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER tag_history_clock_update AFTER UPDATE ON tag_history BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER tag_clock_insert AFTER INSERT ON tags BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER tag_clock_update AFTER UPDATE ON tags BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER tag_membership_insert AFTER INSERT ON photo_tags BEGIN
    UPDATE tags SET revision=revision+1 WHERE id=NEW.tag_id;
END;
CREATE TRIGGER tag_membership_delete AFTER DELETE ON photo_tags BEGIN
    UPDATE tags SET revision=revision+1 WHERE id=OLD.tag_id;
END;
CREATE TRIGGER tag_metadata_insert AFTER INSERT ON metadata_values WHEN NEW.field='tags' BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
END;
CREATE TRIGGER tag_metadata_update AFTER UPDATE ON metadata_values WHEN NEW.field='tags' OR OLD.field='tags' BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
END;
CREATE TRIGGER tag_metadata_delete AFTER DELETE ON metadata_values WHEN OLD.field='tags' BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
END;
INSERT OR IGNORE INTO view_dirty SELECT id FROM photos;

ALTER TABLE drive_metadata_entities RENAME TO drive_metadata_entities_v23;
CREATE TABLE drive_metadata_entities (
    namespace TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('comment','album','person','face','photo','version','representation','tag')),
    remote_id TEXT NOT NULL,
    local_id TEXT NOT NULL,
    PRIMARY KEY(namespace,kind,remote_id),
    UNIQUE(namespace,kind,local_id)
) WITHOUT ROWID;
INSERT INTO drive_metadata_entities SELECT * FROM drive_metadata_entities_v23;
DROP TABLE drive_metadata_entities_v23;
