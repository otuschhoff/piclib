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
		return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM write_authorities w JOIN roots r ON r.id=w.root_id JOIN authorized_roots a ON a.root_id=r.id WHERE w.root_id=? AND w.root_revision=? AND a.revision=w.root_revision AND a.active=1 AND w.active=1 AND r.kind='managed' AND r.forgotten=0)", root.ID, root.Revision).Scan(&approved)
	})
	return
}

func operationClock(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE operations SET plan=json_set(plan,'$.CatalogRevision',(SELECT revision FROM catalog_clock WHERE singleton=1)) WHERE id=?`, id)
	return err
}
