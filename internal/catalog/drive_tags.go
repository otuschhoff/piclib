package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func mergeDriveTags(ctx context.Context, tx *sql.Tx, namespace string, photo ID, in []DriveTag) error {
	labels := []string{}
	seenID := map[string]bool{}
	seenLabel := map[string]bool{}
	for _, remote := range in {
		display, key, err := NormalizeTag(remote.Label)
		if err != nil || remote.ID == "" || len(remote.ID) > 128 || seenID[remote.ID] || seenLabel[key] {
			return fmt.Errorf("%w: invalid or colliding portable tag identity", ErrInvariant)
		}
		seenID[remote.ID] = true
		seenLabel[key] = true
		local, err := driveEntity(ctx, tx, namespace, "tag", remote.ID, "")
		if err != nil {
			return err
		}
		if local == "" {
			if candidate, err := ParseID(remote.ID); err == nil {
				var assigned bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photo_tags WHERE photo_id=? AND tag_id=?)", photo, candidate).Scan(&assigned); err != nil {
					return err
				}
				if assigned {
					local = string(candidate)
				}
			}
		}
		var id ID
		if local == "" {
			id, err = ensureTag(ctx, tx, display)
		} else {
			id, err = ParseID(local)
		}
		if err != nil {
			return err
		}
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Deleted {
			return ErrConflict
		}
		if t.Label != display {
			var collision ID
			err := tx.QueryRowContext(ctx, "SELECT tag_id FROM tag_aliases WHERE normalized=?", key).Scan(&collision)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && collision != id {
				return ErrConflict
			}
			photos, err := affectedTagPhotos(ctx, tx, []ID{id})
			if err != nil {
				return err
			}
			before, err := captureTagState(ctx, tx, []ID{id}, photos)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE tags SET label=?,normalized=?,revision=revision+1 WHERE id=?", display, key, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tag_aliases(normalized,tag_id) VALUES(?,?)", key, id); err != nil {
				return err
			}
			if err := touchTagPhotos(ctx, tx, photos); err != nil {
				return err
			}
			after, err := captureTagState(ctx, tx, []ID{id}, photos)
			if err != nil {
				return err
			}
			if _, err := recordTagHistory(ctx, tx, id, "rename", before, after, []TagOutcome{}); err != nil {
				return err
			}
		}
		if _, err := driveEntity(ctx, tx, namespace, "tag", remote.ID, string(id)); err != nil {
			return err
		}
		labels = append(labels, display)
	}
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=?", photo).Scan(&revision); err != nil {
		return err
	}
	return putTagOverride(ctx, tx, photo, revision+1, labels)
}
