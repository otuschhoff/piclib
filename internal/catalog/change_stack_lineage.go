package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// Stack replay always bumps the physical revision. An exact reversal can
// certify which earlier state it restored for this actor, without rewinding
// revisions or accepting a gap caused by unrelated edits. Keep the root
// revision directly so comparison needs no traversal.
func changeStateRevision(ctx context.Context, tx *sql.Tx, actor ID, domain string, target ID, revision int64) (int64, error) {
	var state int64
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT state_revision FROM catalog_stack_lineage
		WHERE actor_id=? AND domain=? AND target_id=? AND revision=?),?)`,
		actor, domain, target, revision, revision).Scan(&state)
	if err != nil {
		return 0, fmt.Errorf("read %s change lineage: %w", domain, err)
	}
	return state, nil
}

func sameChangeRevision(ctx context.Context, tx *sql.Tx, actor ID, domain string, target ID, current, expected int64) (bool, error) {
	if current == expected {
		return true, nil
	}
	have, err := changeStateRevision(ctx, tx, actor, domain, target, current)
	if err != nil {
		return false, err
	}
	want, err := changeStateRevision(ctx, tx, actor, domain, target, expected)
	return have == want, err
}

func recordStackLineage(ctx context.Context, tx *sql.Tx, actor ID, member stackMember, direction string, receipt changePayload) error {
	if member.kind == "album" {
		restored := member.original.TargetRevision
		if direction == "undo" {
			restored = member.original.BaseRevision
		}
		return setChangeStateRevision(ctx, tx, actor, "album", member.target.V, receipt.TargetRevision, restored)
	}
	for i, item := range member.original.Items {
		if receipt.Items[i].Photo != item.Photo {
			return ErrConflict
		}
		restored := item.Revision
		if direction == "undo" {
			// A recorded title or label edit bumps the photo revision once.
			restored--
		}
		if err := setChangeStateRevision(ctx, tx, actor, "photo", item.Photo, receipt.Items[i].Revision, restored); err != nil {
			return err
		}
	}
	return nil
}

func setChangeStateRevision(ctx context.Context, tx *sql.Tx, actor ID, domain string, target ID, current, restored int64) error {
	state, err := changeStateRevision(ctx, tx, actor, domain, target, restored)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_stack_lineage(actor_id,domain,target_id,revision,state_revision)
		VALUES(?,?,?,?,?)`, actor, domain, target, current, state); err != nil {
		return fmt.Errorf("record %s change lineage: %w", domain, err)
	}
	return nil
}
