CREATE TABLE catalog_changes (
    id INTEGER PRIMARY KEY,
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    original_id INTEGER REFERENCES catalog_changes(id),
    previous_id INTEGER UNIQUE REFERENCES catalog_changes(id),
    direction TEXT NOT NULL CHECK(direction IN ('edit','undo','redo')),
    kind TEXT NOT NULL CHECK(kind IN ('label','album','title')),
    target_id INTEGER,
    target_revision INTEGER NOT NULL,
    summary TEXT NOT NULL,
    created_ns INTEGER NOT NULL,
    payload TEXT NOT NULL CHECK(json_valid(payload)),
    CHECK((direction = 'edit' AND original_id IS NULL AND previous_id IS NULL)
       OR (direction <> 'edit' AND original_id IS NOT NULL AND previous_id IS NOT NULL))
) STRICT;

CREATE INDEX catalog_changes_actor ON catalog_changes(actor_id,id DESC) WHERE original_id IS NULL;
CREATE INDEX catalog_changes_replay ON catalog_changes(original_id,id DESC);
CREATE INDEX catalog_changes_album_revision ON catalog_changes(target_id,target_revision) WHERE kind='album';

CREATE TABLE catalog_change_photos (
    change_id INTEGER NOT NULL REFERENCES catalog_changes(id),
    photo_id INTEGER NOT NULL,
    PRIMARY KEY(change_id,photo_id)
) STRICT;
