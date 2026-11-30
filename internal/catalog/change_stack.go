package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// CatalogStack describes the current actor's next undo and redo. An empty
// summary means that direction is unavailable.
type CatalogStack struct {
	Version string `json:"version"`
	Undo    string `json:"undo"`
	Redo    string `json:"redo"`
}

type changeGroupKey struct{}

const maxChangeGroupItems = 10000

// WithChangeGroup groups consecutive recorded label edits by the same actor
// into one stack step. Use a fresh opaque token of at most 128 bytes per
// logical batch, and submit its chunks sequentially. An empty token disables
// grouping. An intervening journal event for the actor ends the group; at most
// 10,000 changed items can belong to it. Only replay is atomic across chunks:
// each original edit still commits separately and keeps its own history row.
func WithChangeGroup(ctx context.Context, group string) context.Context {
	return context.WithValue(ctx, changeGroupKey{}, group)
}

func pushChangeStack(ctx context.Context, tx *sql.Tx, actor ID, changeID int64, kind string, count int) error {
	var group string
	if kind == "label" {
		group, _ = ctx.Value(changeGroupKey{}).(string)
		if !text(group, 128) {
			return fmt.Errorf("%w: invalid catalog change group", ErrInvariant)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_stack_units WHERE actor_id=? AND undone=1`, actor); err != nil {
		return fmt.Errorf("clear catalog redo branch: %w", err)
	}
	var unitID, previous int64
	var priorGroup string
	var priorCount int
	if group != "" {
		err := tx.QueryRowContext(ctx, `SELECT coalesce(u.id,0),coalesce(u.group_key,''),coalesce(u.item_count,0),
			coalesce(u.last_change_id,0)
			FROM (SELECT (SELECT id FROM catalog_changes WHERE actor_id=? AND id<? ORDER BY id DESC LIMIT 1) AS id) p
			LEFT JOIN catalog_stack_units u ON u.id=(SELECT unit_id FROM catalog_stack_members WHERE change_id=p.id)
				AND u.actor_id=? AND u.undone=0 AND u.last_change_id=p.id`,
			actor, changeID, actor).Scan(&unitID, &priorGroup, &priorCount, &previous)
		if err != nil {
			return fmt.Errorf("read previous catalog group: %w", err)
		}
	}
	if unitID == 0 || priorGroup != group {
		unitID = changeID
		if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_stack_units(id,actor_id,group_key,last_change_id,item_count)
			VALUES(?,?,?,?,?)`, unitID, actor, group, changeID, count); err != nil {
			return fmt.Errorf("create catalog stack unit: %w", err)
		}
	} else {
		if priorCount+count > maxChangeGroupItems {
			return fmt.Errorf("%w: catalog change group exceeds %d items", ErrInvariant, maxChangeGroupItems)
		}
		if err := changed(tx.ExecContext(ctx, `UPDATE catalog_stack_units SET last_change_id=?,item_count=item_count+?
			WHERE id=? AND last_change_id=?`, changeID, count, unitID, previous)); err != nil {
			return fmt.Errorf("extend catalog stack unit: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_stack_members(change_id,unit_id) VALUES(?,?)`, changeID, unitID); err != nil {
		return fmt.Errorf("record catalog stack member: %w", err)
	}
	return nil
}

// A targeted replay can be out of order or partial. It keeps its journal
// semantics, but the touched unit and the divergent redo branch are no longer
// eligible for stack replay.
func invalidateChangeStack(ctx context.Context, tx *sql.Tx, actor ID, changeID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM catalog_stack_units WHERE actor_id=? AND
		(undone=1 OR id=(SELECT unit_id FROM catalog_stack_members WHERE change_id=?))`, actor, changeID)
	if err != nil {
		return fmt.Errorf("invalidate catalog stack after targeted replay: %w", err)
	}
	return nil
}

type stackHead struct {
	id      int64
	summary string
}

func readChangeStack(ctx context.Context, q principalQuery, actor ID) (version string, undo, redo stackHead, err error) {
	// Select the actual heads before testing visibility. A hidden group blocks
	// its direction; an older visible edit must not be replayed instead.
	var event int64
	err = q.QueryRowContext(ctx, `WITH heads AS (
		SELECT coalesce((SELECT max(id) FROM catalog_stack_units WHERE actor_id=?1 AND undone=0),0) AS undo,
		       coalesce((SELECT min(id) FROM catalog_stack_units WHERE actor_id=?1 AND undone=1),0) AS redo
	), visible AS (
		SELECT u.id,CASE WHEN u.id=u.last_change_id THEN c.summary ELSE 'Edited labels' END AS summary
		FROM heads h JOIN catalog_stack_units u ON u.id IN (h.undo,h.redo)
		JOIN catalog_changes c ON c.id=u.id
		WHERE ?2 OR NOT EXISTS (
			SELECT 1 FROM catalog_stack_members m JOIN catalog_change_photos cp ON cp.change_id=m.change_id
			JOIN photos p ON p.id=cp.photo_id WHERE m.unit_id=u.id AND p.private=1
		)
	)
	SELECT coalesce((SELECT max(id) FROM catalog_changes WHERE actor_id=?1),0),
		coalesce((SELECT id FROM visible WHERE id=h.undo),0),
		coalesce((SELECT summary FROM visible WHERE id=h.undo),''),
		coalesce((SELECT id FROM visible WHERE id=h.redo),0),
		coalesce((SELECT summary FROM visible WHERE id=h.redo),'')
	FROM heads h`, actor, privateAccess(ctx)).Scan(&event, &undo.id, &undo.summary, &redo.id, &redo.summary)
	if err != nil {
		return "", undo, redo, fmt.Errorf("read catalog stack: %w", err)
	}
	return strconv.FormatInt(event, 10), undo, redo, nil
}

// ChangeStack returns the actor's current stack version and visible head
// summaries. Changes from before the stack migration remain in My changes.
func (s *Store) ChangeStack(ctx context.Context) (out CatalogStack, err error) {
	a, err := changeActor(ctx)
	if err != nil {
		return out, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		version, undo, redo, err := readChangeStack(ctx, db, a.Principal.ID)
		if err != nil {
			return err
		}
		out = CatalogStack{Version: version, Undo: undo.summary, Redo: redo.summary}
		return nil
	})
	return
}

// StepChangeStack replays the actor's current head in the requested direction
// and advances the stack in the same transaction. A stale version, unavailable
// direction, or conflicting item returns ErrConflict without changing anything.
func (s *Store) StepChangeStack(ctx context.Context, version, direction string) (CatalogReplay, error) {
	a, err := changeActor(ctx)
	if err != nil {
		return CatalogReplay{}, err
	}
	if version == "" || direction != "undo" && direction != "redo" {
		return CatalogReplay{}, ErrInvariant
	}
	a.Capability, a.Action = EditLibrary, direction+" catalog change stack"
	var out CatalogReplay
	err = s.write(WithAuthority(ctx, a), func(ctx context.Context, tx *sql.Tx) error {
		current, undo, redo, err := readChangeStack(ctx, tx, a.Principal.ID)
		if err != nil {
			return err
		}
		head := undo
		if direction == "redo" {
			head = redo
		}
		if current != version || head.id == 0 {
			return ErrConflict
		}
		members, err := readStackMembers(ctx, tx, head.id)
		if err != nil {
			return err
		}
		if len(members) == 0 {
			return ErrConflict
		}
		if direction == "undo" {
			slices.Reverse(members)
		}
		for _, m := range members {
			if nextChangeDirection(m.direction) != direction {
				return ErrConflict
			}
			receipt, err := replayChangeItems(ctx, tx, a.Principal.ID, m.kind, m.target.V, m.latest, true)
			if err != nil {
				return err
			}
			if len(receipt.Items) == 0 || len(receipt.Items) != len(m.original.Items) {
				return ErrConflict
			}
			if err := recordStackLineage(ctx, tx, a.Principal.ID, m, direction, receipt); err != nil {
				return err
			}
			if _, err := insertCatalogChange(ctx, tx, a.Principal.ID, m.kind, m.target.V, m.summary,
				direction, &m.id, &m.latestID, receipt); err != nil {
				return err
			}
			out.Changed += len(receipt.Items)
		}
		return changed(tx.ExecContext(ctx, `UPDATE catalog_stack_units SET undone=? WHERE id=?`, direction == "undo", head.id))
	})
	if err != nil {
		return CatalogReplay{}, err
	}
	return out, nil
}

type stackMember struct {
	id, latestID             int64
	kind, summary, direction string
	target                   sql.Null[ID]
	original, latest         changePayload
}

func readStackMembers(ctx context.Context, tx *sql.Tx, unitID int64) ([]stackMember, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.id,c.kind,c.target_id,c.summary,c.payload,
		coalesce(l.id,c.id),coalesce(l.direction,'edit'),coalesce(l.payload,c.payload)
		FROM catalog_stack_members m JOIN catalog_changes c ON c.id=m.change_id `+latestCatalogChange+`
		WHERE m.unit_id=? ORDER BY m.change_id`, unitID)
	if err != nil {
		return nil, fmt.Errorf("read catalog stack members: %w", err)
	}
	defer rows.Close()
	var members []stackMember
	for rows.Next() {
		var m stackMember
		var original, latest string
		if err := rows.Scan(&m.id, &m.kind, &m.target, &m.summary, &original, &m.latestID, &m.direction, &latest); err != nil {
			return nil, fmt.Errorf("scan catalog stack member: %w", err)
		}
		if err := json.Unmarshal([]byte(original), &m.original); err != nil {
			return nil, fmt.Errorf("decode original catalog stack member: %w", err)
		}
		if err := json.Unmarshal([]byte(latest), &m.latest); err != nil {
			return nil, fmt.Errorf("decode latest catalog stack member: %w", err)
		}
		members = append(members, m)
	}
	return members, rows.Err()
}
