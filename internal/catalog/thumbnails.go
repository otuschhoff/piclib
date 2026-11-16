package catalog

import (
	"context"
	"database/sql"
	"time"
)

func (s *Store) CachedThumbnail(ctx context.Context, key string) (jpeg []byte, provenance string, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT jpeg,provenance FROM thumbnail_cache WHERE cache_key=?", key).Scan(&jpeg, &provenance)
	})
	if err == nil {
		err = s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "UPDATE thumbnail_cache SET accessed_ns=? WHERE cache_key=?", time.Now().UnixNano(), key)
			return err
		})
	}
	return
}
func (s *Store) CacheThumbnail(ctx context.Context, key string, jpeg []byte, provenance string) error {
	if !canonicalHash(key) || len(jpeg) == 0 || len(jpeg) > 2<<20 {
		return ErrInvariant
	}
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thumbnail_cache(cache_key,jpeg,provenance,accessed_ns) VALUES(?,?,?,?) ON CONFLICT(cache_key) DO UPDATE SET accessed_ns=excluded.accessed_ns", key, jpeg, provenance, time.Now().UnixNano()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM thumbnail_cache WHERE cache_key IN (SELECT cache_key FROM thumbnail_cache ORDER BY accessed_ns DESC LIMIT -1 OFFSET 64)")
		return err
	})
}

func (s *Store) thumbnailWrite(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	// Parallel cache inserts and LRU touches must not flood the catalog writer.
	select {
	case s.thumbnailWrites <- struct{}{}:
		defer func() { <-s.thumbnailWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.write(ctx, fn)
}

func (s *Store) PhotoFiles(ctx context.Context, photo ID) (result []ObservedFile, err error) {
	result = make([]ObservedFile, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE v.photo_id=? AND p.deleted=0 ORDER BY f.id LIMIT 101", photo)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			result = append(result, f)
			if len(result) > 100 {
				return ErrBusy
			}
		}
		return rows.Err()
	})
	return
}
