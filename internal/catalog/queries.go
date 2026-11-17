package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var ErrStaleCursor = errors.New("catalog changed; restart pagination")

type Credential struct {
	Hash     string
	Revision int64
}

func (s *Store) Owner(ctx context.Context) (Credential, error) {
	var credential Credential
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT password_hash,revision FROM owner_credentials WHERE singleton=1").Scan(&credential.Hash, &credential.Revision)
	})
	return credential, err
}

func (s *Store) SetOwnerHash(ctx context.Context, expected int64, hash string) error {
	if expected <= 0 || len(hash) > 256 || len(hash) < 64 || !text(hash, 256) {
		return fmt.Errorf("invalid owner credential")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE owner_credentials SET password_hash=?,revision=revision+1 WHERE singleton=1 AND revision=?", hash, expected))
	})
}

type PhotoPage struct {
	Photos   []Photo
	Revision int64
	Library  string
	More     bool
}

func (s *Store) ListPhotos(ctx context.Context, after ID, limit int, expected int64) (PhotoPage, error) {
	if limit < 1 || limit > 200 || expected < 0 {
		return PhotoPage{}, fmt.Errorf("invalid page bounds")
	}
	var afterNumber int64
	if after != "" {
		var err error
		afterNumber, err = after.Int64()
		if err != nil {
			return PhotoPage{}, err
		}
	}
	page := PhotoPage{Photos: make([]Photo, 0)}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT c.revision,l.uuid FROM catalog_clock c CROSS JOIN library_info l WHERE c.singleton=1 AND l.singleton=1").Scan(&page.Revision, &page.Library); err != nil {
			return err
		}
		if expected != 0 && page.Revision != expected {
			return ErrStaleCursor
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,description,preferred_version_id,revision,private FROM photos WHERE deleted=0 AND (private=0 OR ?) AND id>? ORDER BY id LIMIT ?", privateAccess(ctx), afterNumber, limit+1)
		if err != nil {
			return err
		}
		for rows.Next() {
			var photo Photo
			var preferred sql.NullInt64
			if err := rows.Scan(&photo.ID, &photo.Description, &preferred, &photo.Revision, &photo.Private); err != nil {
				return errors.Join(err, rows.Close())
			}
			photo.PreferredVersion, err = optionalID(preferred)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			page.Photos = append(page.Photos, photo)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		page.More = len(page.Photos) > limit
		if page.More {
			page.Photos = page.Photos[:limit]
		}
		return tx.Commit()
	})
	if err != nil {
		return PhotoPage{}, err
	}
	return page, nil
}
