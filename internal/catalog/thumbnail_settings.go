package catalog

import (
	"context"
	"database/sql"
)

const (
	DefaultThumbnailFetchWorkers    = 64
	DefaultThumbnailGenerateWorkers = 16
	MaxThumbnailWorkers             = 128
)

type ThumbnailSettings struct {
	FetchWorkers    int
	GenerateWorkers int
	Revision        int64
}

func (s *Store) ThumbnailSettings(ctx context.Context) (settings ThumbnailSettings, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT fetch_workers,generate_workers,revision FROM thumbnail_settings WHERE singleton=1").Scan(&settings.FetchWorkers, &settings.GenerateWorkers, &settings.Revision)
	})
	return
}

func (s *Store) SetThumbnailSettings(ctx context.Context, expected int64, fetchWorkers, generateWorkers int) (settings ThumbnailSettings, err error) {
	if expected < 1 || fetchWorkers < 1 || fetchWorkers > MaxThumbnailWorkers || generateWorkers < 1 || generateWorkers > MaxThumbnailWorkers {
		return settings, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE thumbnail_settings SET fetch_workers=?,generate_workers=?,revision=revision+1 WHERE singleton=1 AND revision=?", fetchWorkers, generateWorkers, expected)); err != nil {
			return err
		}
		settings = ThumbnailSettings{fetchWorkers, generateWorkers, expected + 1}
		noteChange(ctx, ChangeThumbnailIdle)
		return nil
	})
	return
}
