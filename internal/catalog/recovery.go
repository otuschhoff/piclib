package catalog

import (
	"context"
	"database/sql"
)

type RecoverySummary struct{ TrackedBytes, EligibleBytes, StagingReservedBytes, StagingCommittedBytes int64 }

func (s *Store) RecoverySummary(ctx context.Context) (out RecoverySummary, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, `SELECT
			coalesce(sum(CASE WHEN state IN ('retired','retiring') THEN coalesce(json_extract(recovered,'$.Size'),0) ELSE 0 END+coalesce(json_extract(undo_signature,'$.Size'),0)),0),
			coalesce(sum(CASE WHEN state IN ('retired','retiring') AND recovered_at>0 AND recovered_at<=unixepoch()-2592000 THEN coalesce(json_extract(recovered,'$.Size'),0) ELSE 0 END+
				CASE WHEN undo_at>0 AND undo_at<=unixepoch()-2592000 THEN coalesce(json_extract(undo_signature,'$.Size'),0) ELSE 0 END),0)
			FROM operation_entries`).Scan(&out.TrackedBytes, &out.EligibleBytes); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT coalesce(sum(bytes),0),coalesce(sum(offset),0) FROM upload_sessions WHERE state!='expired'").Scan(&out.StagingReservedBytes, &out.StagingCommittedBytes)
	})
	return
}
func (s *Store) OperationEntryFailure(ctx context.Context, id string, ordinal int, detail string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE operation_entries SET error=? WHERE operation_id=? AND ordinal=?", detail, id, ordinal)
		return err
	})
}
