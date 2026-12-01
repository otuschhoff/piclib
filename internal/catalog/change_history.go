package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

type changeState struct {
	Position  *int64
	Text      string
	Markdown  bool `json:",omitempty"`
	Overrides []int64
	Assigned  bool
}

type changeItem struct {
	Photo         ID
	Before, After changeState
	Revision      int64
}

type changePayload struct {
	BaseRevision        int64
	TargetRevision      int64
	TagIdentityRevision int64 `json:",omitempty"`
	TagKey              string
	Items               []changeItem
}

const catalogChangeTagIdentity = `coalesce((SELECT revision FROM catalog_stack_tag_identity WHERE tag_id=tags.id),0)`

func recordCatalogChange(ctx context.Context, tx *sql.Tx, kind string, target ID, summary string, payload changePayload) error {
	a, ok := ContextAuthority(ctx)
	if !ok || len(payload.Items) == 0 {
		return nil
	}
	if kind == "label" {
		if err := tx.QueryRowContext(ctx, "SELECT "+catalogChangeTagIdentity+" FROM tags WHERE id=?", target).Scan(&payload.TagIdentityRevision); err != nil {
			return fmt.Errorf("read label identity revision: %w", err)
		}
	}
	id, err := insertCatalogChange(ctx, tx, a.Principal.ID, kind, target, summary, "edit", nil, nil, payload)
	if err != nil {
		return err
	}
	return pushChangeStack(ctx, tx, a.Principal.ID, id, kind, len(payload.Items))
}

func insertCatalogChange(ctx context.Context, tx *sql.Tx, actor ID, kind string, target ID, summary, direction string, original, previous *int64, payload changePayload) (int64, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("encode catalog change: %w", err)
	}
	var targetID *ID
	if target != "" {
		targetID = &target
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO catalog_changes(actor_id,kind,target_id,target_revision,summary,direction,original_id,previous_id,created_ns,payload)
		VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING id`, actor, kind, targetID, payload.TargetRevision, summary, direction, original, previous, time.Now().UnixNano(), string(data)).Scan(&id); err != nil {
		return 0, fmt.Errorf("record catalog change: %w", err)
	}
	if original == nil {
		for _, item := range payload.Items {
			if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_change_photos(change_id,photo_id) VALUES(?,?)`, id, item.Photo); err != nil {
				return 0, fmt.Errorf("index catalog change photo: %w", err)
			}
		}
	}
	return id, nil
}

type CatalogChange struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	CreatedAt string `json:"createdAt"`
	Count     int    `json:"count"`
	Direction string `json:"direction"`
	Version   string `json:"version"`
}

type CatalogChanges struct {
	Changes []CatalogChange `json:"changes"`
	Next    string          `json:"next"`
}

type CatalogReplay struct {
	Changed int `json:"changed"`
	Skipped int `json:"skipped"`
}

const catalogChangeVisible = `NOT EXISTS(
	SELECT 1 FROM catalog_change_photos cp JOIN photos p ON p.id=cp.photo_id
	WHERE cp.change_id=c.id AND p.private=1 AND NOT ?)`

const latestCatalogChange = `LEFT JOIN catalog_changes l ON l.id=(
	SELECT id FROM catalog_changes WHERE original_id=c.id ORDER BY id DESC LIMIT 1)`

func changeActor(ctx context.Context) (Authority, error) {
	a, ok := ContextAuthority(ctx)
	if !ok || !a.Principal.Allows(EditLibrary) {
		return Authority{}, ErrForbidden
	}
	return a, nil
}

// ListCatalogChanges returns the authenticated editor's visible changes, newest first.
func (s *Store) ListCatalogChanges(ctx context.Context, before int64, kind string, photo, target ID) (out CatalogChanges, err error) {
	out.Changes = []CatalogChange{}
	a, err := changeActor(ctx)
	if err != nil {
		return out, err
	}
	if before < 0 || kind != "" && kind != "album" && kind != "label" && kind != "title" {
		return out, ErrInvariant
	}
	const limit = 30
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT c.id,c.kind,c.summary,c.created_ns,
			(SELECT count(*) FROM catalog_change_photos WHERE change_id=c.id),
			coalesce(l.id,c.id),coalesce(l.direction,'edit')
			FROM catalog_changes c `+latestCatalogChange+`
			WHERE c.actor_id=? AND c.original_id IS NULL AND (?=0 OR c.id<?) AND (?='' OR c.kind=?)
			AND (?='' OR c.target_id=?) AND (?='' OR EXISTS(
				SELECT 1 FROM catalog_change_photos WHERE change_id=c.id AND photo_id=?))
			AND `+catalogChangeVisible+` ORDER BY c.id DESC LIMIT ?`,
			a.Principal.ID, before, before, kind, kind, string(target), optionalChangeID(target),
			string(photo), optionalChangeID(photo), privateAccess(ctx), limit+1)
		if err != nil {
			return fmt.Errorf("list catalog changes: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var row CatalogChange
			var id, created, version int64
			var direction string
			if err := rows.Scan(&id, &row.Kind, &row.Summary, &created, &row.Count, &version, &direction); err != nil {
				return fmt.Errorf("read catalog change: %w", err)
			}
			if len(out.Changes) == limit {
				out.Next = out.Changes[limit-1].ID
				break
			}
			row.ID, row.Version = strconv.FormatInt(id, 10), strconv.FormatInt(version, 10)
			row.CreatedAt = time.Unix(0, created).UTC().Format(time.RFC3339Nano)
			row.Direction = nextChangeDirection(direction)
			out.Changes = append(out.Changes, row)
		}
		return rows.Err()
	})
	return
}

func optionalChangeID(id ID) *ID {
	if id == "" {
		return nil
	}
	return &id
}

func nextChangeDirection(last string) string {
	if last == "undo" {
		return "redo"
	}
	return "undo"
}

// ReplayCatalogChange reverses the latest operation in a change chain. The next
// replay can reverse only items this operation actually changed.
func (s *Store) ReplayCatalogChange(ctx context.Context, id, version int64, direction string) (out CatalogReplay, err error) {
	a, err := changeActor(ctx)
	if err != nil {
		return out, err
	}
	if id <= 0 || version <= 0 || (direction != "undo" && direction != "redo") {
		return out, ErrInvariant
	}
	a.Capability, a.Action = EditLibrary, direction+" catalog change "+strconv.FormatInt(id, 10)
	err = s.write(WithAuthority(ctx, a), func(ctx context.Context, tx *sql.Tx) error {
		var kind, summary, last, data string
		var target ID
		var latestID int64
		var storedTarget sql.Null[ID]
		err := tx.QueryRowContext(ctx, `SELECT c.kind,c.target_id,c.summary,coalesce(l.id,c.id),
			coalesce(l.direction,'edit'),coalesce(l.payload,c.payload)
			FROM catalog_changes c `+latestCatalogChange+`
			WHERE c.id=? AND c.actor_id=? AND c.original_id IS NULL AND `+catalogChangeVisible,
			id, a.Principal.ID, privateAccess(ctx)).Scan(&kind, &storedTarget, &summary, &latestID, &last, &data)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read change for replay: %w", err)
		}
		if latestID != version || nextChangeDirection(last) != direction {
			return ErrConflict
		}
		if storedTarget.Valid {
			target = storedTarget.V
		}
		var payload changePayload
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return fmt.Errorf("decode catalog change: %w", err)
		}
		receipt, err := replayChangeItems(ctx, tx, a.Principal.ID, kind, target, payload, false)
		if err != nil {
			return err
		}
		if len(receipt.Items) == 0 {
			return ErrConflict
		}
		if _, err := insertCatalogChange(ctx, tx, a.Principal.ID, kind, target, summary, direction, &id, &latestID, receipt); err != nil {
			return err
		}
		if err := invalidateChangeStack(ctx, tx, a.Principal.ID, id); err != nil {
			return err
		}
		out = CatalogReplay{Changed: len(receipt.Items), Skipped: len(payload.Items) - len(receipt.Items)}
		return nil
	})
	return
}

func replayChangeItems(ctx context.Context, tx *sql.Tx, actor ID, kind string, target ID, payload changePayload, strict bool) (changePayload, error) {
	receipt := changePayload{TargetRevision: payload.TargetRevision, TagIdentityRevision: payload.TagIdentityRevision, TagKey: payload.TagKey}
	if kind == "label" {
		var key string
		var revision int64
		err := tx.QueryRowContext(ctx, "SELECT normalized,"+catalogChangeTagIdentity+" FROM tags WHERE id=? AND deleted=0", target).Scan(&key, &revision)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (key != payload.TagKey || strict && revision != payload.TagIdentityRevision) {
			return receipt, ErrConflict
		}
		if err != nil {
			return receipt, err
		}
	}
	if kind == "album" {
		var revision int64
		err := tx.QueryRowContext(ctx, "SELECT revision FROM albums WHERE id=? AND deleted=0 AND kind='manual'", target).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return receipt, ErrConflict
		}
		if err != nil {
			return receipt, err
		}
		matches, err := sameChangeRevision(ctx, tx, actor, "album", target, revision, payload.TargetRevision)
		if err != nil {
			return receipt, err
		}
		if !matches {
			if strict {
				return receipt, ErrConflict
			}
			affected, err := laterAlbumMembers(ctx, tx, target, payload.TargetRevision, revision)
			if err != nil {
				return receipt, err
			}
			items := make([]changeItem, 0, len(payload.Items))
			for _, item := range payload.Items {
				if !affected[item.Photo] {
					items = append(items, item)
				}
			}
			payload.Items = items
			receipt.TargetRevision = revision
		}
		receipt.BaseRevision = revision
	}
	for _, item := range payload.Items {
		var revision int64
		err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=? AND deleted=0", item.Photo).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			if strict {
				return receipt, ErrConflict
			}
			continue
		}
		if err != nil {
			return receipt, err
		}
		if kind != "album" {
			matches, err := sameChangeRevision(ctx, tx, actor, "photo", item.Photo, revision, item.Revision)
			if err != nil {
				return receipt, err
			}
			if !matches {
				if strict {
					return receipt, ErrConflict
				}
				continue
			}
		}
		switch kind {
		case "label":
			var assigned bool
			err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photo_tags WHERE photo_id=? AND tag_id=?)", item.Photo, target).Scan(&assigned)
			if err == nil {
				if assigned != item.After.Assigned {
					err = ErrConflict
				} else {
					err = replayLabel(ctx, tx, item)
				}
			}
		case "album":
			err = replayMembership(ctx, tx, target, item)
		case "title":
			err = replayTitle(ctx, tx, target, item)
		default:
			return receipt, ErrInvariant
		}
		if errors.Is(err, ErrConflict) {
			if strict {
				return receipt, err
			}
			continue
		}
		if err != nil {
			return receipt, err
		}
		if kind != "album" {
			if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=?", item.Photo, revision)); err != nil {
				return receipt, err
			}
			item.Revision = revision + 1
		}
		item.Before, item.After = item.After, item.Before
		receipt.Items = append(receipt.Items, item)
	}
	if len(receipt.Items) > 0 {
		switch kind {
		case "label":
			if err := refreshTagViews(ctx, tx); err != nil {
				return receipt, err
			}
			for _, item := range receipt.Items {
				var assigned bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photo_tags WHERE photo_id=? AND tag_id=?)", item.Photo, target).Scan(&assigned); err != nil {
					return receipt, err
				}
				if assigned != item.After.Assigned {
					return receipt, ErrConflict
				}
			}
		case "album":
			if err := tx.QueryRowContext(ctx, "SELECT revision FROM albums WHERE id=?", target).Scan(&receipt.TargetRevision); err != nil {
				return receipt, err
			}
		}
	}
	return receipt, nil
}

// A gap can contain a reorder, a rename, or an unattributed edit. Fail closed
// instead of assuming the missing revision did not touch a member.
func laterAlbumMembers(ctx context.Context, tx *sql.Tx, album ID, from, to int64) (map[ID]bool, error) {
	if to <= from || to-from > 100 {
		return nil, ErrConflict
	}
	rows, err := tx.QueryContext(ctx, `SELECT target_revision,payload FROM catalog_changes
		WHERE kind='album' AND target_id=? AND target_revision>? AND target_revision<=?
		ORDER BY target_revision`, album, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	affected := map[ID]bool{}
	for rows.Next() {
		var revision int64
		var data string
		if err := rows.Scan(&revision, &data); err != nil {
			return nil, err
		}
		var change changePayload
		if err := json.Unmarshal([]byte(data), &change); err != nil {
			return nil, err
		}
		if change.BaseRevision != from || change.TargetRevision != revision {
			return nil, ErrConflict
		}
		for _, item := range change.Items {
			affected[item.Photo] = true
		}
		from = revision
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if from != to {
		return nil, ErrConflict
	}
	return affected, nil
}

func replayLabel(ctx context.Context, tx *sql.Tx, item changeItem) error {
	state, err := captureTagState(ctx, tx, nil, []ID{item.Photo})
	if err != nil {
		return err
	}
	if len(state.Photos) != 1 || !slices.Equal(state.Photos[0].Accepted, item.After.Overrides) {
		return ErrConflict
	}
	for _, id := range item.Before.Overrides {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM metadata_values WHERE id=? AND photo_id=? AND field='tags' AND source_ref=?)", id, item.Photo, overrideRef).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrConflict
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND field='tags' AND version_id IS NULL AND representation_id IS NULL AND source_kind='user' AND source_ref=? AND accepted=1`, item.Photo, overrideRef); err != nil {
		return err
	}
	for _, id := range item.Before.Overrides {
		if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=1 WHERE id=? AND photo_id=?`, id, item.Photo); err != nil {
			return err
		}
	}
	return nil
}

func albumPosition(ctx context.Context, tx *sql.Tx, album, photo ID) (*int64, error) {
	var pos int64
	err := tx.QueryRowContext(ctx, "SELECT position FROM album_photos WHERE album_id=? AND photo_id=?", album, photo).Scan(&pos)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &pos, nil
}

func replayMembership(ctx context.Context, tx *sql.Tx, album ID, item changeItem) error {
	before, after := item.Before.Position, item.After.Position
	pos, err := albumPosition(ctx, tx, album, item.Photo)
	if err != nil {
		return err
	}
	if (pos == nil) != (after == nil) || pos != nil && *pos != *after {
		return ErrConflict
	}
	if before == nil {
		return changed(tx.ExecContext(ctx, "DELETE FROM album_photos WHERE album_id=? AND photo_id=?", album, item.Photo))
	}
	return changed(tx.ExecContext(ctx, `INSERT INTO album_photos(album_id,photo_id,position)
		SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM album_photos WHERE album_id=? AND position=?)`, album, item.Photo, *before, album, *before))
}

func replayTitle(ctx context.Context, tx *sql.Tx, version ID, item changeItem) error {
	if version == "" {
		current, revision, err := readPhotoDescription(ctx, tx, item.Photo)
		if err != nil {
			return err
		}
		if !sameDescription(current, item.After) {
			return ErrConflict
		}
		_, caption, err := renderDescription(item.Before)
		if err != nil {
			return err
		}
		return writePhotoDescription(ctx, tx, item.Photo, revision+1, item.Before, caption)
	}
	return changed(tx.ExecContext(ctx, `UPDATE photo_versions SET title=?,revision=revision+1
		WHERE id=? AND photo_id=? AND title=? AND id IN (SELECT id FROM migration_visible_versions)`, item.Before.Text, version, item.Photo, item.After.Text))
}

func recordTitleChange(ctx context.Context, tx *sql.Tx, photo, version ID, revision int64, before, after string) error {
	if before == after {
		return nil
	}
	return recordCatalogChange(ctx, tx, "title", version, "Renamed photo version", changePayload{Items: []changeItem{
		{Photo: photo, Before: changeState{Text: before}, After: changeState{Text: after}, Revision: revision},
	}})
}

func recordDescriptionChange(ctx context.Context, tx *sql.Tx, photo ID, revision int64, before, after changeState) error {
	if sameDescription(before, after) {
		return nil
	}
	return recordCatalogChange(ctx, tx, "title", "", "Edited photo description", changePayload{Items: []changeItem{
		{Photo: photo, Before: before, After: after, Revision: revision},
	}})
}
