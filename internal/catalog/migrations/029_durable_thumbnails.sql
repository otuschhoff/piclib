CREATE TABLE thumbnail_cache_files (
    cache_key TEXT PRIMARY KEY REFERENCES thumbnail_cache(cache_key) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    source_revision TEXT NOT NULL CHECK(length(source_revision)=64),
    kind TEXT NOT NULL CHECK(kind IN ('thumbnail','preview-1280-jpeg90-v1')),
    UNIQUE(file_id,kind)
) STRICT;
CREATE INDEX thumbnail_cache_kind ON thumbnail_cache_files(kind,cache_key);

CREATE TRIGGER thumbnail_file_status AFTER UPDATE OF status ON file_instances
WHEN NEW.status IN ('missing','retired') AND OLD.status!=NEW.status BEGIN
    DELETE FROM thumbnail_cache WHERE cache_key IN (
        SELECT cache_key FROM thumbnail_cache_files WHERE file_id=NEW.id
    );
END;
CREATE TRIGGER thumbnail_file_delete BEFORE DELETE ON file_instances BEGIN
    DELETE FROM thumbnail_cache WHERE cache_key IN (
        SELECT cache_key FROM thumbnail_cache_files WHERE file_id=OLD.id
    );
END;
CREATE TRIGGER thumbnail_observation_update AFTER UPDATE OF signature,sha256,pipeline ON file_observations
WHEN OLD.signature!=NEW.signature OR OLD.sha256!=NEW.sha256 OR OLD.pipeline!=NEW.pipeline BEGIN
    DELETE FROM thumbnail_cache WHERE cache_key IN (
        SELECT cache_key FROM thumbnail_cache_files WHERE file_id=NEW.file_id
    );
END;
CREATE TRIGGER thumbnail_observation_delete BEFORE DELETE ON file_observations BEGIN
    DELETE FROM thumbnail_cache WHERE cache_key IN (
        SELECT cache_key FROM thumbnail_cache_files WHERE file_id=OLD.file_id
    );
END;
CREATE TRIGGER thumbnail_photo_deleted AFTER UPDATE OF deleted ON photos
WHEN NEW.deleted=1 AND OLD.deleted=0 BEGIN
    DELETE FROM thumbnail_cache WHERE cache_key IN (
        SELECT c.cache_key FROM photo_versions v
        JOIN representations r ON r.version_id=v.id
        JOIN file_instances f ON f.representation_id=r.id
        JOIN thumbnail_cache_files c ON c.file_id=f.id WHERE v.photo_id=NEW.id
    );
END;
