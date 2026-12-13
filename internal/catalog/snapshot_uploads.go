package catalog

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Store) RestoredUploads(ctx context.Context) (out []Upload, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+uploadColumns+" FROM upload_sessions WHERE state='complete' ORDER BY id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			upload, err := scanUpload(rows)
			if err != nil {
				return err
			}
			out = append(out, upload)
			if len(out) > 1000 {
				return ErrInvariant
			}
		}
		return rows.Err()
	})
	return
}
func (s *Store) RebindRestoredUpload(ctx context.Context, id, hash string, sig source.Signature) error {
	if !canonicalHash(hash) || sig.Size < 1 {
		return ErrInvariant
	}
	data, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE upload_sessions SET signature=? WHERE id=? AND sha256=? AND bytes=? AND state='complete'", string(data), id, hash, sig.Size))
	})
}
