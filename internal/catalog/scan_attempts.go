package catalog

import (
	"context"
	"database/sql"
)

func (s *Store) AttemptDiscovery(ctx context.Context, e Discovery) (Discovery, error) {
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE scan_entries SET attempts=attempts+1,revision=revision+1 WHERE id=? AND revision=? AND state='pending' AND attempts<3", e.ID, e.Revision))
	})
	if err != nil {
		return Discovery{}, err
	}
	e.Attempts++
	e.Revision++
	return e, nil
}
func (s *Store) RetryDiscovery(ctx context.Context, e Discovery, code string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE scan_entries SET state='pending',error_code=?,revision=revision+1 WHERE id=? AND revision=? AND attempts<3", code, e.ID, e.Revision))
	})
}
