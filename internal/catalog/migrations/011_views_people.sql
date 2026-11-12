CREATE TABLE photo_views (
    photo_id INTEGER PRIMARY KEY REFERENCES photos(id) ON DELETE CASCADE,
    date_key TEXT NOT NULL,
    date_bucket TEXT NOT NULL,
    date_precision TEXT NOT NULL,
    date_state TEXT NOT NULL,
    latitude REAL,
    longitude REAL,
    location_state TEXT NOT NULL,
    place TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX view_timeline ON photo_views(date_bucket,date_key,photo_id);
CREATE INDEX view_spatial ON photo_views(latitude,longitude,photo_id) WHERE location_state='located';
CREATE TABLE view_dirty (photo_id INTEGER PRIMARY KEY) STRICT;
INSERT INTO view_dirty SELECT id FROM photos;
CREATE TRIGGER view_photo_insert AFTER INSERT ON photos BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.id);
END;
CREATE TRIGGER view_photo_update AFTER UPDATE OF preferred_version_id,deleted ON photos BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.id);
END;
CREATE TRIGGER view_metadata_insert AFTER INSERT ON metadata_values WHEN NEW.field IN ('capture_date','location') BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
END;
CREATE TRIGGER view_metadata_update AFTER UPDATE ON metadata_values WHEN NEW.field IN ('capture_date','location') OR OLD.field IN ('capture_date','location') BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
END;
CREATE TRIGGER view_metadata_delete AFTER DELETE ON metadata_values WHEN OLD.field IN ('capture_date','location') BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
END;
CREATE TRIGGER view_version_insert AFTER INSERT ON photo_versions BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
END;
CREATE TRIGGER view_version_update AFTER UPDATE OF photo_id,preferred_representation_id ON photo_versions BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
    INSERT OR IGNORE INTO view_dirty VALUES(NEW.photo_id);
END;
CREATE TRIGGER view_rep_insert AFTER INSERT ON representations BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT photo_id FROM photo_versions WHERE id=NEW.version_id;
END;
CREATE TRIGGER view_rep_update AFTER UPDATE OF version_id ON representations BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT photo_id FROM photo_versions WHERE id IN (OLD.version_id,NEW.version_id);
END;
CREATE TRIGGER view_file_insert AFTER INSERT ON file_instances BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT v.photo_id FROM photo_versions v JOIN representations r ON r.version_id=v.id WHERE r.id=NEW.representation_id;
END;
CREATE TRIGGER view_file_update AFTER UPDATE OF representation_id,status ON file_instances BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT v.photo_id FROM photo_versions v JOIN representations r ON r.version_id=v.id WHERE r.id IN (OLD.representation_id,NEW.representation_id);
END;
CREATE TRIGGER view_zone AFTER UPDATE OF timezone ON library_info BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT id FROM photos;
END;
CREATE TRIGGER view_photo_delete AFTER DELETE ON photos BEGIN
    DELETE FROM view_dirty WHERE photo_id=OLD.id;
END;
CREATE TRIGGER view_version_delete AFTER DELETE ON photo_versions BEGIN
    INSERT OR IGNORE INTO view_dirty VALUES(OLD.photo_id);
END;
CREATE TRIGGER view_rep_delete AFTER DELETE ON representations BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT photo_id FROM photo_versions WHERE id=OLD.version_id;
END;
CREATE TRIGGER view_file_delete AFTER DELETE ON file_instances BEGIN
    INSERT OR IGNORE INTO view_dirty SELECT v.photo_id FROM photo_versions v JOIN representations r ON r.version_id=v.id WHERE r.id=OLD.representation_id;
END;

CREATE TABLE people (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 128),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1))
) STRICT;
CREATE TABLE faces (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    representation_id INTEGER NOT NULL REFERENCES representations(id),
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    source_revision TEXT NOT NULL,
    person_id TEXT REFERENCES people(id),
    state TEXT NOT NULL CHECK(state IN ('confirmed','unknown','ignored','not_face')),
    x REAL NOT NULL CHECK(x>=0 AND x<1),
    y REAL NOT NULL CHECK(y>=0 AND y<1),
    w REAL NOT NULL CHECK(w>0 AND x+w<=1.000000001),
    h REAL NOT NULL CHECK(h>0 AND y+h<=1.000000001),
    basis TEXT NOT NULL CHECK(basis IN ('upright_full','representation_preview')),
    provenance TEXT NOT NULL CHECK(json_valid(provenance)),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1)),
    CHECK((state='confirmed')=(person_id IS NOT NULL))
) STRICT;
CREATE INDEX face_person ON faces(person_id,representation_id) WHERE deleted=0;
CREATE INDEX face_representation ON faces(representation_id,state) WHERE deleted=0;
CREATE TABLE people_history (
    id TEXT PRIMARY KEY CHECK(length(id)=36),
    action TEXT NOT NULL,
    before_json TEXT NOT NULL CHECK(json_valid(before_json)),
    after_clock INTEGER NOT NULL,
    undone INTEGER NOT NULL DEFAULT 0 CHECK(undone IN (0,1))
) STRICT;
CREATE TRIGGER people_insert AFTER INSERT ON people BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER people_update AFTER UPDATE ON people BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER face_insert AFTER INSERT ON faces BEGIN
    UPDATE people SET revision=revision+1 WHERE id=NEW.person_id;
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER face_update AFTER UPDATE ON faces BEGIN
    UPDATE people SET revision=revision+1 WHERE id IN (OLD.person_id,NEW.person_id);
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TABLE map_provider (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    revision INTEGER NOT NULL DEFAULT 1,
    tiles TEXT NOT NULL DEFAULT '',
    geocoder TEXT NOT NULL DEFAULT '',
    attribution TEXT NOT NULL DEFAULT '',
    tiles_enabled INTEGER NOT NULL DEFAULT 0 CHECK(tiles_enabled IN (0,1)),
    geocoder_enabled INTEGER NOT NULL DEFAULT 0 CHECK(geocoder_enabled IN (0,1))
) STRICT;
INSERT INTO map_provider(singleton) VALUES(1);
CREATE TABLE map_cache (
    key TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK(kind IN ('tile','geocode')),
    content_type TEXT NOT NULL,
    data BLOB NOT NULL CHECK(length(data)<=524288),
    used_ns INTEGER NOT NULL
) STRICT;
CREATE INDEX map_cache_eviction ON map_cache(kind,used_ns);
