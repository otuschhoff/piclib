package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

type PhotoHistoryEvent struct {
	ID         string `json:"id"`
	Actor      string `json:"actor"`
	CreatedAt  string `json:"createdAt"`
	Kind       string `json:"kind"`
	Direction  string `json:"direction"`
	Summary    string `json:"summary"`
	Before     string `json:"before"`
	After      string `json:"after"`
	CanRestore bool   `json:"canRestore"`
}

type PhotoHistory struct {
	Events []PhotoHistoryEvent `json:"events"`
	Next   string              `json:"next"`
}

func liveHistoryPhoto(ctx context.Context, tx *sql.Tx, photo ID) (int64, error) {
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT revision FROM photos WHERE id=? AND deleted=0 AND (private=0 OR ?)`, photo, privateAccess(ctx)).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return revision, err
}

// PhotoChangeHistory returns authorized edits and replays affecting one photo.
func (s *Store) PhotoChangeHistory(ctx context.Context, photo ID, before int64) (PhotoHistory, error) {
	out := PhotoHistory{Events: []PhotoHistoryEvent{}}
	a, ok := ContextAuthority(ctx)
	if !ok || !a.Principal.Allows(ReadLibrary) {
		return out, ErrForbidden
	}
	if before < 0 {
		return out, ErrInvariant
	}
	const limit = 30
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := checkAuthority(ctx, tx); err != nil {
			return err
		}
		if _, err := liveHistoryPhoto(ctx, tx, photo); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `WITH events AS (
			SELECT e.id,e.kind,e.target_id,e.direction,e.summary,e.created_ns,e.payload,p.username
			FROM catalog_change_photos cp JOIN catalog_changes e ON e.id=cp.change_id JOIN principals p ON p.id=e.actor_id
			WHERE cp.photo_id=? AND (?=0 OR e.id<?)
			UNION ALL
			SELECT e.id,e.kind,e.target_id,e.direction,e.summary,e.created_ns,e.payload,p.username
			FROM catalog_change_photos cp JOIN catalog_changes e ON e.original_id=cp.change_id
			JOIN principals p ON p.id=e.actor_id WHERE cp.photo_id=? AND (?=0 OR e.id<?)
		)
		SELECT events.id,kind,target_id IS NOT NULL,direction,summary,created_ns,username,
			coalesce(json_extract(item.value,'$.Before.Text'),''),
			coalesce(json_extract(item.value,'$.After.Text'),''),
			coalesce(json_extract(item.value,'$.Before.Assigned'),0),
			coalesce(json_extract(item.value,'$.After.Assigned'),0),
			json_extract(item.value,'$.Before.Position'),json_extract(item.value,'$.After.Position')
		FROM events JOIN json_each(events.payload,'$.Items') item ON json_extract(item.value,'$.Photo')=?
		ORDER BY events.id DESC LIMIT ?`, photo, before, before, photo, before, before, string(photo), limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e PhotoHistoryEvent
			var id, created int64
			var hasTarget, assignedBefore, assignedAfter bool
			var posBefore, posAfter sql.NullInt64
			if err := rows.Scan(
				&id, &e.Kind, &hasTarget, &e.Direction, &e.Summary, &created, &e.Actor, &e.Before, &e.After,
				&assignedBefore, &assignedAfter, &posBefore, &posAfter,
			); err != nil {
				return err
			}
			if len(out.Events) == limit {
				out.Next = out.Events[limit-1].ID
				break
			}
			e.ID = strconv.FormatInt(id, 10)
			e.CreatedAt = time.Unix(0, created).UTC().Format(time.RFC3339Nano)
			switch e.Kind {
			case "label":
				e.Before, e.After = membershipValue(assignedBefore), membershipValue(assignedAfter)
			case "album":
				e.Before, e.After = positionValue(posBefore), positionValue(posAfter)
			case "title":
				e.CanRestore = !hasTarget || a.Principal.Allows(EditLibrary)
				if !hasTarget {
					e.Kind = "description"
				}
			}
			out.Events = append(out.Events, e)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		return tx.Commit()
	})
	return out, err
}

func membershipValue(assigned bool) string {
	if assigned {
		return "Assigned"
	}
	return "Not assigned"
}

func positionValue(pos sql.NullInt64) string {
	if pos.Valid {
		return fmt.Sprintf("In album (order %d)", pos.Int64)
	}
	return "Not in album"
}

// RestorePhotoHistoryText restores one title or description as a new edit.
func (s *Store) RestorePhotoHistoryText(ctx context.Context, photo ID, event, expected int64, side string) (CatalogReplay, error) {
	var out CatalogReplay
	a, err := descriptionActor(ctx)
	if err != nil {
		return out, err
	}
	if event <= 0 || expected <= 0 || side != "before" && side != "after" {
		return out, ErrInvariant
	}
	a.Action = "restore photo history value"
	err = s.write(WithAuthority(ctx, a), func(ctx context.Context, tx *sql.Tx) error {
		revision, err := liveHistoryPhoto(ctx, tx, photo)
		if err != nil {
			return err
		}
		var version sql.Null[ID]
		var data string
		err = tx.QueryRowContext(ctx, `SELECT c.target_id,c.payload FROM catalog_changes c
			WHERE c.id=? AND c.kind='title' AND EXISTS(
				SELECT 1 FROM catalog_change_photos WHERE change_id=coalesce(c.original_id,c.id) AND photo_id=?)`, event, photo).Scan(&version, &data)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if version.Valid && !a.Principal.Allows(EditLibrary) {
			return ErrForbidden
		}
		if revision != expected {
			return ErrConflict
		}
		var payload changePayload
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return err
		}
		for _, item := range payload.Items {
			if item.Photo != photo {
				continue
			}
			value := item.Before
			if side == "after" {
				value = item.After
			}
			var current changeState
			if version.Valid {
				err = tx.QueryRowContext(ctx, `SELECT title FROM migration_visible_versions WHERE id=? AND photo_id=?`,
					version.V, photo).Scan(&current.Text)
			} else {
				current, _, err = readPhotoDescription(ctx, tx, photo)
			}
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			if sameDescription(current, value) {
				return nil
			}
			item.Before, item.After = value, current
			if err := replayTitle(ctx, tx, version.V, item); err != nil {
				return err
			}
			if err := changed(tx.ExecContext(ctx, `UPDATE photos SET revision=revision+1 WHERE id=? AND revision=?`, photo, revision)); err != nil {
				return err
			}
			if version.Valid {
				err = recordTitleChange(ctx, tx, photo, version.V, revision+1, current.Text, value.Text)
			} else {
				err = recordDescriptionChange(ctx, tx, photo, revision+1, current, value)
			}
			if err != nil {
				return err
			}
			out.Changed = 1
			return nil
		}
		return ErrNotFound
	})
	return out, err
}
