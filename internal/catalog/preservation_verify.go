package catalog

import (
	"context"
	"database/sql"
)

func (s *Store) VerificationSamples(ctx context.Context, root ID, limit int) (out []ObservedFile, err error) {
	if limit < 1 || limit > 3 {
		return nil, ErrInvariant
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" WHERE f.root_id=? AND f.status IN ('present','offline','missing') ORDER BY f.id LIMIT ?", root, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			file, err := scanObserved(rows)
			if err != nil {
				return err
			}
			out = append(out, file)
		}
		return rows.Err()
	})
	return
}
func (s *Store) RecoveryInventory(ctx context.Context) (total, unsettled int, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(state NOT IN ('completed','undone')),0) FROM operations").Scan(&total, &unsettled)
	})
	return
}
