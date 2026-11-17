DROP TRIGGER thumbnail_file_status;
DROP TRIGGER thumbnail_file_delete;
DROP TRIGGER thumbnail_observation_update;
DROP TRIGGER thumbnail_observation_delete;
DROP TRIGGER thumbnail_photo_deleted;
DROP TRIGGER statistics_thumbnail_insert;
DROP TRIGGER statistics_thumbnail_update;
DROP TRIGGER statistics_thumbnail_delete;

ALTER TABLE thumbnail_cache_files RENAME TO thumbnail_cache_owners_legacy;
ALTER TABLE thumbnail_cache RENAME TO thumbnail_cache_legacy;
CREATE TABLE thumbnail_cache (
    cache_key TEXT PRIMARY KEY CHECK(length(cache_key)=64 AND cache_key NOT GLOB '*[^0-9a-f]*'),
    bytes INTEGER NOT NULL CHECK(bytes BETWEEN 1 AND 2097152),
    sha256 TEXT NOT NULL CHECK(sha256='' OR (length(sha256)=64 AND sha256 NOT GLOB '*[^0-9a-f]*')),
    provenance TEXT NOT NULL CHECK(json_valid(provenance)),
    accessed_ns INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('thumbnail','preview-1280-jpeg90-v1'))
) STRICT;
INSERT INTO thumbnail_cache
SELECT c.cache_key,length(c.jpeg),'',c.provenance,c.accessed_ns,coalesce(f.kind,'thumbnail')
FROM thumbnail_cache_legacy c LEFT JOIN thumbnail_cache_owners_legacy f USING(cache_key);
CREATE TABLE thumbnail_cache_files (
    cache_key TEXT PRIMARY KEY REFERENCES thumbnail_cache(cache_key) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    source_revision TEXT NOT NULL CHECK(length(source_revision)=64),
    kind TEXT NOT NULL CHECK(kind IN ('thumbnail','preview-1280-jpeg90-v1')),
    UNIQUE(file_id,kind)
) STRICT;
INSERT INTO thumbnail_cache_files SELECT * FROM thumbnail_cache_owners_legacy;
DROP TABLE thumbnail_cache_owners_legacy;
CREATE INDEX thumbnail_cache_kind ON thumbnail_cache_files(kind,cache_key);
CREATE TABLE thumbnail_cache_deletions (
    cache_key TEXT NOT NULL CHECK(length(cache_key)=64 AND cache_key NOT GLOB '*[^0-9a-f]*'),
    kind TEXT NOT NULL CHECK(kind IN ('thumbnail','preview-1280-jpeg90-v1')),
    PRIMARY KEY(cache_key,kind)
) STRICT;
CREATE TRIGGER thumbnail_cache_delete AFTER DELETE ON thumbnail_cache BEGIN
    INSERT OR IGNORE INTO thumbnail_cache_deletions VALUES(OLD.cache_key,OLD.kind);
    DELETE FROM thumbnail_cache_legacy WHERE cache_key=OLD.cache_key;
END;
CREATE TRIGGER thumbnail_cache_move AFTER UPDATE OF kind ON thumbnail_cache
WHEN OLD.kind!=NEW.kind BEGIN
    INSERT OR IGNORE INTO thumbnail_cache_deletions VALUES(OLD.cache_key,OLD.kind);
END;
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
CREATE TRIGGER statistics_thumbnail_insert AFTER INSERT ON thumbnail_cache BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_thumbnail_update AFTER UPDATE OF bytes ON thumbnail_cache WHEN OLD.bytes!=NEW.bytes BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_thumbnail_delete AFTER DELETE ON thumbnail_cache BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
