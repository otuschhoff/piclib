-- Links never transfer ownership of either photo graph or its annotations.
CREATE TABLE raw_jpeg_pairs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    raw_file_id INTEGER NOT NULL REFERENCES file_instances(id),
    jpeg_file_id INTEGER NOT NULL REFERENCES file_instances(id),
    source TEXT NOT NULL CHECK(source IN ('manual','automatic')),
    active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    ended_reason TEXT NOT NULL DEFAULT '' CHECK(ended_reason IN ('','unpaired','invalidated')),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    CHECK(raw_file_id!=jpeg_file_id),
    CHECK((active=1 AND ended_reason='') OR (active=0 AND ended_reason!=''))
) STRICT;
CREATE UNIQUE INDEX pair_active_raw ON raw_jpeg_pairs(raw_file_id) WHERE active=1;
CREATE UNIQUE INDEX pair_active_jpeg ON raw_jpeg_pairs(jpeg_file_id) WHERE active=1;
CREATE INDEX pair_history_jpeg ON raw_jpeg_pairs(jpeg_file_id);
CREATE INDEX pair_history_raw ON raw_jpeg_pairs(raw_file_id);

CREATE VIEW pairing_eligible_files AS
SELECT f.id,f.representation_id,f.root_id,f.relative_path,f.status,f.size_bytes,f.modified_ns,f.revision,
       v.photo_id,o.signature,o.sha256,o.pipeline,o.extraction,r.format,r.width,r.height
FROM file_instances f
JOIN file_observations o ON o.file_id=f.id
JOIN representations r ON r.id=f.representation_id
JOIN photo_versions v ON v.id=r.version_id
JOIN photos p ON p.id=v.photo_id
JOIN authorized_roots a ON a.root_id=f.root_id
WHERE f.status!='retired' AND p.deleted=0 AND a.active=1
  AND r.format IN ('orf','jpeg') AND json_extract(o.extraction,'$.format')=r.format;

-- Exact, case-preserving parent/stem lookup; only known image extensions qualify.
CREATE INDEX pairing_present_stem ON file_instances(root_id,
    CASE WHEN lower(substr(relative_path,-4)) IN ('.orf','.jpg') THEN substr(relative_path,1,length(relative_path)-4)
         WHEN lower(substr(relative_path,-5))='.jpeg' THEN substr(relative_path,1,length(relative_path)-5) END,
    id) WHERE status='present';
CREATE VIEW pairing_candidates AS
SELECT *, CASE WHEN lower(substr(relative_path,-4)) IN ('.orf','.jpg') THEN substr(relative_path,1,length(relative_path)-4)
               WHEN lower(substr(relative_path,-5))='.jpeg' THEN substr(relative_path,1,length(relative_path)-5) END AS stem
FROM pairing_eligible_files WHERE status='present';

CREATE TRIGGER clock_pairs_insert AFTER INSERT ON raw_jpeg_pairs BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER clock_pairs_update AFTER UPDATE ON raw_jpeg_pairs BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER clock_pairs_delete AFTER DELETE ON raw_jpeg_pairs BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER clock_grants_insert AFTER INSERT ON authorized_roots WHEN NEW.active=1 BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER clock_grants_update AFTER UPDATE ON authorized_roots
WHEN NEW.active!=OLD.active OR (NEW.active=1 AND
    (NEW.revision!=OLD.revision OR NEW.device!=OLD.device OR NEW.inode!=OLD.inode)) BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;
CREATE TRIGGER clock_grants_delete AFTER DELETE ON authorized_roots WHEN OLD.active=1 BEGIN
    UPDATE catalog_clock SET revision=revision+1;
END;

CREATE TRIGGER pair_insert_guard BEFORE INSERT ON raw_jpeg_pairs WHEN NEW.active=1 BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM pairing_eligible_files raw JOIN pairing_eligible_files jpeg
        ON raw.photo_id!=jpeg.photo_id
        WHERE raw.id=NEW.raw_file_id AND raw.format='orf'
          AND jpeg.id=NEW.jpeg_file_id AND jpeg.format='jpeg'
    ) OR EXISTS (
        SELECT 1 FROM raw_jpeg_pairs WHERE active=1 AND
        (raw_file_id IN (NEW.raw_file_id,NEW.jpeg_file_id) OR jpeg_file_id IN (NEW.raw_file_id,NEW.jpeg_file_id))
    ) THEN RAISE(ABORT,'invalid pair members') END;
END;
CREATE TRIGGER pair_identity_guard BEFORE UPDATE ON raw_jpeg_pairs
WHEN NEW.raw_file_id!=OLD.raw_file_id OR NEW.jpeg_file_id!=OLD.jpeg_file_id
  OR NEW.source!=OLD.source OR (OLD.active=0 AND NEW.active=1)
BEGIN SELECT RAISE(ABORT,'pair identity is immutable'); END;

CREATE TRIGGER pair_file_invalidation AFTER UPDATE ON file_instances
WHEN NEW.status='retired' OR NEW.root_id!=OLD.root_id OR NEW.representation_id!=OLD.representation_id
BEGIN
    UPDATE raw_jpeg_pairs SET active=0,ended_reason='invalidated',revision=revision+1
    WHERE active=1 AND (raw_file_id=NEW.id OR jpeg_file_id=NEW.id);
END;
CREATE TRIGGER pair_photo_invalidation AFTER UPDATE OF deleted ON photos WHEN NEW.deleted=1 BEGIN
    UPDATE raw_jpeg_pairs SET active=0,ended_reason='invalidated',revision=revision+1
    WHERE active=1 AND (raw_file_id IN (
        SELECT f.id FROM file_instances f JOIN representations r ON r.id=f.representation_id
        JOIN photo_versions v ON v.id=r.version_id WHERE v.photo_id=NEW.id
    ) OR jpeg_file_id IN (
        SELECT f.id FROM file_instances f JOIN representations r ON r.id=f.representation_id
        JOIN photo_versions v ON v.id=r.version_id WHERE v.photo_id=NEW.id
    ));
END;
CREATE TRIGGER pair_root_invalidation AFTER UPDATE ON authorized_roots WHEN NEW.active=0 BEGIN
    UPDATE raw_jpeg_pairs SET active=0,ended_reason='invalidated',revision=revision+1
    WHERE active=1 AND (raw_file_id IN (SELECT id FROM file_instances WHERE root_id=NEW.root_id)
        OR jpeg_file_id IN (SELECT id FROM file_instances WHERE root_id=NEW.root_id));
END;
CREATE TRIGGER pair_content_invalidation AFTER UPDATE ON file_observations
WHEN NEW.sha256!=OLD.sha256 OR NEW.device!=OLD.device OR NEW.inode!=OLD.inode OR NEW.birth!=OLD.birth BEGIN
    UPDATE raw_jpeg_pairs SET active=0,ended_reason='invalidated',revision=revision+1
    WHERE active=1 AND (raw_file_id=NEW.file_id OR jpeg_file_id=NEW.file_id);
END;
CREATE TRIGGER pair_format_invalidation AFTER UPDATE OF format ON representations WHEN NEW.format!=OLD.format BEGIN
    UPDATE raw_jpeg_pairs SET active=0,ended_reason='invalidated',revision=revision+1
    WHERE active=1 AND (raw_file_id IN (SELECT id FROM file_instances WHERE representation_id=NEW.id)
        OR jpeg_file_id IN (SELECT id FROM file_instances WHERE representation_id=NEW.id));
END;
