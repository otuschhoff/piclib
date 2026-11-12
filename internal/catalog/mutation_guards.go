package catalog

import (
	"context"
	"database/sql"
)

func noActiveScan(ctx context.Context, tx *sql.Tx, root ID) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE root_id=? AND kind=? AND state IN ('queued','running','interrupted','cancel_requested')", root, ScanKind).Scan(&count); err != nil {
		return err
	}

	if count > 0 {
		return ErrBusy
	}
	return nil
}

func (s *Store) WriteApproved(ctx context.Context, root AuthorizedRoot) (approved bool, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM write_authorities WHERE root_id=? AND root_revision=? AND active=1)", root.ID, root.Revision).Scan(&approved)
	})
	return
}

func operationClock(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE operations SET plan=json_set(plan,'$.CatalogRevision',(SELECT revision FROM catalog_clock WHERE singleton=1)) WHERE id=?`, id)
	return err
}
