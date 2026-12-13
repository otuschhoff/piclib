package catalog

import (
	"context"
	"database/sql"

	"github.com/otuschhoff/piclib/internal/source"
)

const DefaultScanWorkers = 4
const MaxScanWorkers = source.MaxScanWorkers

type ScanSettings struct {
	Workers  int
	Revision int64
}

func (s *Store) ScanSettings(ctx context.Context) (settings ScanSettings, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT workers,revision FROM scan_settings WHERE singleton=1").Scan(&settings.Workers, &settings.Revision)
	})
	return
}

func (s *Store) SetScanSettings(ctx context.Context, expected int64, workers int) (settings ScanSettings, err error) {
	if expected < 1 || workers < 1 || workers > MaxScanWorkers {
		return settings, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE scan_settings SET workers=?,revision=revision+1 WHERE singleton=1 AND revision=?", workers, expected)); err != nil {
			return err
		}
		settings = ScanSettings{Workers: workers, Revision: expected + 1}
		return nil
	})
	return
}
