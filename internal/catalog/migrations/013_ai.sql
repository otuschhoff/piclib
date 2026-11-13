CREATE TABLE ai_config (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
    recognition INTEGER NOT NULL DEFAULT 0 CHECK(recognition IN (0,1) AND recognition<=enabled),
    model TEXT NOT NULL DEFAULT '' CHECK(length(model)<=256 AND (enabled=0 OR length(model)>0)),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
INSERT INTO ai_config(singleton) VALUES(1);
CREATE TABLE ai_analyses (
    id INTEGER PRIMARY KEY,
    file_id INTEGER NOT NULL REFERENCES file_instances(id),
    representation_id INTEGER NOT NULL REFERENCES representations(id),
    source_revision TEXT NOT NULL CHECK(length(source_revision)=64),
    model TEXT NOT NULL,
    config_revision INTEGER NOT NULL,
    root_id INTEGER NOT NULL REFERENCES authorized_roots(root_id),
    root_revision INTEGER NOT NULL,
    signature TEXT NOT NULL CHECK(json_valid(signature)),
    source_hash TEXT NOT NULL CHECK(length(source_hash)=64),
    pipeline TEXT NOT NULL,
    UNIQUE(file_id,source_revision,model,config_revision)
) STRICT;
CREATE TABLE ai_faces (
    face_id TEXT PRIMARY KEY REFERENCES faces(id) ON DELETE CASCADE,
    analysis_id INTEGER NOT NULL REFERENCES ai_analyses(id) ON DELETE CASCADE,
    confidence REAL NOT NULL CHECK(confidence>=0 AND confidence<=1),
    embedding BLOB CHECK(embedding IS NULL OR length(embedding) BETWEEN 1 AND 4096),
    detection_x REAL NOT NULL,
    detection_y REAL NOT NULL,
    detection_w REAL NOT NULL,
    detection_h REAL NOT NULL,
    detection_basis TEXT NOT NULL CHECK(detection_basis IN ('upright_full','representation_preview'))
) STRICT;
CREATE INDEX ai_face_analysis ON ai_faces(analysis_id);
CREATE INDEX ai_analysis_model ON ai_analyses(model,file_id);
-- Native review/delete operations must never leave accessible biometric blobs.
-- Conservatively erase on unassignment too: native person deletion first unassigns faces.
CREATE TRIGGER ai_face_review AFTER UPDATE ON faces
WHEN NEW.deleted=1 OR NEW.state IN ('ignored','not_face')
    OR (OLD.person_id IS NOT NULL AND NEW.person_id IS NULL)
    OR OLD.x!=NEW.x OR OLD.y!=NEW.y OR OLD.w!=NEW.w OR OLD.h!=NEW.h OR OLD.basis!=NEW.basis
    OR OLD.file_id!=NEW.file_id OR OLD.representation_id!=NEW.representation_id OR OLD.source_revision!=NEW.source_revision
BEGIN
    UPDATE ai_faces SET embedding=NULL WHERE face_id=NEW.id;
END;
CREATE TRIGGER ai_person_delete AFTER UPDATE OF deleted ON people WHEN NEW.deleted=1 BEGIN
    UPDATE ai_faces SET embedding=NULL WHERE face_id IN (SELECT id FROM faces WHERE person_id=NEW.id);
END;
