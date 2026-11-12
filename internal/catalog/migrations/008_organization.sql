ALTER TABLE photos ADD COLUMN next_version_number INTEGER NOT NULL DEFAULT 1 CHECK(next_version_number>0);
UPDATE photos SET next_version_number=coalesce((SELECT max(number)+1 FROM photo_versions WHERE photo_id=photos.id),1);
ALTER TABLE photo_versions ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
UPDATE photo_versions SET position=number;
CREATE TRIGGER version_number_insert AFTER INSERT ON photo_versions BEGIN
    UPDATE photos SET next_version_number=max(next_version_number,NEW.number+1) WHERE id=NEW.photo_id;
END;
CREATE TRIGGER version_number_update AFTER UPDATE OF number,photo_id ON photo_versions BEGIN
    UPDATE photos SET next_version_number=max(next_version_number,NEW.number+1) WHERE id=NEW.photo_id;
END;

CREATE TABLE comments (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    origin_photo_id INTEGER NOT NULL REFERENCES photos(id),
    version_id INTEGER,
    source TEXT NOT NULL CHECK(length(source) BETWEEN 1 AND 65536),
    readable TEXT NOT NULL,
    format TEXT NOT NULL CHECK(format IN ('plain','markdown')),
    author TEXT NOT NULL CHECK(length(author) BETWEEN 1 AND 128),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    FOREIGN KEY(photo_id,version_id) REFERENCES photo_versions(photo_id,id)
) STRICT;
CREATE INDEX comments_photo ON comments(photo_id,created_at,id);
CREATE TABLE comment_revisions (
    comment_id TEXT NOT NULL REFERENCES comments(id),
    revision INTEGER NOT NULL,
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    version_id INTEGER REFERENCES photo_versions(id),
    source TEXT NOT NULL,
    format TEXT NOT NULL,
    author TEXT NOT NULL,
    deleted INTEGER NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY(comment_id,revision)
) STRICT;
CREATE VIRTUAL TABLE comment_search USING fts5(photo_id UNINDEXED,comment_id UNINDEXED,source,readable,tokenize='unicode61');
CREATE TRIGGER comment_insert AFTER INSERT ON comments BEGIN
    INSERT INTO comment_revisions VALUES(NEW.id,NEW.revision,NEW.photo_id,NEW.version_id,NEW.source,NEW.format,NEW.author,NEW.deleted,NEW.updated_at);
    INSERT INTO comment_search(rowid,photo_id,comment_id,source,readable) SELECT NEW.rowid,NEW.photo_id,NEW.id,NEW.source,NEW.readable WHERE NEW.deleted=0;
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER comment_update AFTER UPDATE ON comments BEGIN
    INSERT INTO comment_revisions VALUES(NEW.id,NEW.revision,NEW.photo_id,NEW.version_id,NEW.source,NEW.format,NEW.author,NEW.deleted,NEW.updated_at);
    DELETE FROM comment_search WHERE rowid=OLD.rowid;
    INSERT INTO comment_search(rowid,photo_id,comment_id,source,readable) SELECT NEW.rowid,NEW.photo_id,NEW.id,NEW.source,NEW.readable WHERE NEW.deleted=0;
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE VIRTUAL TABLE version_search USING fts5(photo_id UNINDEXED,version_id UNINDEXED,title,label,tokenize='unicode61');
INSERT INTO version_search(rowid,photo_id,version_id,title,label) SELECT id,photo_id,id,title,'v'||number FROM photo_versions;
CREATE TRIGGER version_search_insert AFTER INSERT ON photo_versions BEGIN
    INSERT INTO version_search(rowid,photo_id,version_id,title,label) VALUES(NEW.id,NEW.photo_id,NEW.id,NEW.title,'v'||NEW.number);
END;
CREATE TRIGGER version_search_update AFTER UPDATE ON photo_versions BEGIN
    DELETE FROM version_search WHERE rowid=OLD.id;
    INSERT INTO version_search(rowid,photo_id,version_id,title,label) VALUES(NEW.id,NEW.photo_id,NEW.id,NEW.title,'v'||NEW.number);
END;
CREATE TRIGGER version_search_delete AFTER DELETE ON photo_versions BEGIN
    DELETE FROM version_search WHERE rowid=OLD.id;
END;
CREATE VIRTUAL TABLE photo_search USING fts5(photo_id UNINDEXED,description,tokenize='unicode61');
INSERT INTO photo_search(rowid,photo_id,description) SELECT id,id,description FROM photos WHERE deleted=0;
CREATE TRIGGER photo_search_insert AFTER INSERT ON photos WHEN NEW.deleted=0 BEGIN
    INSERT INTO photo_search(rowid,photo_id,description) VALUES(NEW.id,NEW.id,NEW.description);
END;
CREATE TRIGGER photo_search_update AFTER UPDATE ON photos BEGIN
    DELETE FROM photo_search WHERE rowid=OLD.id;
    INSERT INTO photo_search(rowid,photo_id,description) SELECT NEW.id,NEW.id,NEW.description WHERE NEW.deleted=0;
END;
CREATE TRIGGER photo_search_delete AFTER DELETE ON photos BEGIN
    DELETE FROM photo_search WHERE rowid=OLD.id;
END;

CREATE TABLE albums (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id INTEGER REFERENCES albums(id),
    kind TEXT NOT NULL CHECK(kind IN ('folder','manual','smart')),
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 256),
    description TEXT NOT NULL DEFAULT '',
    rule TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(rule)),
    position INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1))
) STRICT;
CREATE INDEX albums_parent ON albums(parent_id,position,id);
CREATE TABLE album_photos (
    album_id INTEGER NOT NULL REFERENCES albums(id),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    position INTEGER NOT NULL,
    PRIMARY KEY(album_id,photo_id)
) STRICT;
CREATE INDEX album_photo_lookup ON album_photos(photo_id,album_id);
CREATE TRIGGER album_insert AFTER INSERT ON albums BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER album_update AFTER UPDATE ON albums BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER album_member_insert AFTER INSERT ON album_photos BEGIN
    UPDATE albums SET revision=revision+1 WHERE id=NEW.album_id;
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER album_member_update AFTER UPDATE ON album_photos BEGIN
    UPDATE albums SET revision=revision+1 WHERE id=NEW.album_id;
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER album_member_delete AFTER DELETE ON album_photos BEGIN
    UPDATE albums SET revision=revision+1 WHERE id=OLD.album_id;
    UPDATE catalog_clock SET revision=revision+1;
END;

CREATE TABLE photo_id_aliases (
    alias_id INTEGER PRIMARY KEY REFERENCES photos(id),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    CHECK(alias_id!=photo_id)
) STRICT;
CREATE TABLE photo_group_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK(kind IN ('group','detach')),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    snapshot TEXT NOT NULL CHECK(json_valid(snapshot)),
    after_revision INTEGER NOT NULL DEFAULT 0,
    undone INTEGER NOT NULL DEFAULT 0 CHECK(undone IN (0,1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE INDEX photo_alias_target ON photo_id_aliases(photo_id,alias_id);
CREATE INDEX group_history_photo ON photo_group_history(photo_id,id);
CREATE TABLE photo_group_versions (
    group_id INTEGER NOT NULL REFERENCES photo_group_history(id),
    version_id INTEGER NOT NULL REFERENCES photo_versions(id),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    number INTEGER NOT NULL,
    PRIMARY KEY(group_id,version_id)
) STRICT;
CREATE INDEX group_version_origins ON photo_group_versions(version_id,group_id);
CREATE INDEX group_version_photos ON photo_group_versions(photo_id,group_id);
