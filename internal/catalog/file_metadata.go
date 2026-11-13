package catalog

import (
	"context"
	"database/sql"
	"errors"
)

func (s *Store) FileMetadata(ctx context.Context, file ID) (view MetadataView, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		var photo ID
		var version, representation sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT v.photo_id,v.id,r.id FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id WHERE f.id=?`, file).Scan(&photo, &version, &representation); err != nil {
			return err
		}
		view, err = metadataViewWithScope(ctx, tx, photo, version, representation)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
