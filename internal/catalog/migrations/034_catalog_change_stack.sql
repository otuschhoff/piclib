CREATE INDEX catalog_changes_actor_events ON catalog_changes(actor_id,id DESC);
CREATE INDEX catalog_change_photos_timeline ON catalog_change_photos(photo_id,change_id);

-- A tag's public revision also changes when any photo joins or leaves it.
-- Track only changes to the identity used to interpret replayed overrides.
CREATE TABLE catalog_stack_tag_identity (
    tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL CHECK(revision > 0)
) STRICT;

CREATE TRIGGER catalog_stack_tag_identity_update
AFTER UPDATE OF label,normalized,deleted,merged_into ON tags
WHEN NEW.label IS NOT OLD.label OR NEW.normalized IS NOT OLD.normalized
  OR NEW.deleted IS NOT OLD.deleted OR NEW.merged_into IS NOT OLD.merged_into
BEGIN
    INSERT INTO catalog_stack_tag_identity(tag_id,revision) VALUES(NEW.id,1)
    ON CONFLICT(tag_id) DO UPDATE SET revision=revision+1;
END;

CREATE TABLE catalog_stack_units (
    id INTEGER PRIMARY KEY REFERENCES catalog_changes(id),
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    undone INTEGER NOT NULL DEFAULT 0 CHECK(undone IN (0,1)),
    group_key TEXT NOT NULL DEFAULT '',
    last_change_id INTEGER NOT NULL REFERENCES catalog_changes(id),
    item_count INTEGER NOT NULL CHECK(item_count > 0)
) STRICT;

CREATE INDEX catalog_stack_head ON catalog_stack_units(actor_id,undone,id);

CREATE TABLE catalog_stack_members (
    change_id INTEGER PRIMARY KEY REFERENCES catalog_changes(id),
    unit_id INTEGER NOT NULL REFERENCES catalog_stack_units(id) ON DELETE CASCADE
) STRICT;

CREATE INDEX catalog_stack_members_unit ON catalog_stack_members(unit_id,change_id);

CREATE TABLE catalog_stack_lineage (
    actor_id INTEGER NOT NULL REFERENCES principals(id),
    domain TEXT NOT NULL CHECK(domain IN ('photo','album')),
    target_id INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    state_revision INTEGER NOT NULL CHECK(state_revision < revision),
    PRIMARY KEY(actor_id,domain,target_id,revision)
) STRICT;
