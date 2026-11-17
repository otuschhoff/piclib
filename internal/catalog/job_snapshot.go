package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func (s *Store) JobSnapshot(ctx context.Context, id ID, after, limit int) (job Job, items []JobItem, err error) {
	if after < 0 || limit < 1 || limit > 200 {
		return Job{}, nil, fmt.Errorf("invalid item page")
	}
	items = make([]JobItem, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := requireJobPrivacy(ctx, tx, id); err != nil {
			return err
		}
		job, err = scanJob(tx.QueryRowContext(ctx, "SELECT "+scopedJobColumns(ctx)+" FROM jobs j WHERE j.id=?", id))
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+itemColumns+" FROM job_items WHERE job_id=? AND ordinal>? AND (? OR "+publicJobItem+") ORDER BY ordinal LIMIT ?", id, after, privateAccess(ctx), limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			item, err := scanItem(rows)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			items = append(items, item)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
