package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type MapProvider struct {
	Revision                      int64
	Tiles, Geocoder, Attribution  string
	TilesEnabled, GeocoderEnabled bool
}

func (s *Store) MapProvider(ctx context.Context) (p MapProvider, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT revision,tiles,geocoder,attribution,tiles_enabled,geocoder_enabled FROM map_provider").Scan(&p.Revision, &p.Tiles, &p.Geocoder, &p.Attribution, &p.TilesEnabled, &p.GeocoderEnabled)
	})
	return
}
func (s *Store) SetMapProvider(ctx context.Context, p MapProvider) error {
	if p.Revision <= 0 || !text(p.Tiles, 2048) || !text(p.Geocoder, 2048) || !text(p.Attribution, 1024) {
		return fmt.Errorf("%w: invalid map provider settings", ErrInvariant)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "UPDATE map_provider SET tiles=?,geocoder=?,attribution=?,tiles_enabled=?,geocoder_enabled=?,revision=revision+1 WHERE revision=?", p.Tiles, p.Geocoder, p.Attribution, p.TilesEnabled, p.GeocoderEnabled, p.Revision)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM map_cache")
		return err
	})
}
func (s *Store) MapCache(ctx context.Context, key string) (kind string, data []byte, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT content_type,data FROM map_cache WHERE key=?", key).Scan(&kind, &data)
	})
	return
}
func (s *Store) CacheMap(ctx context.Context, revision int64, key, kind, contentType string, data []byte) error {
	if len(data) > 524288 || len(key) != 64 || (kind != "tile" && kind != "geocode") {
		return fmt.Errorf("%w: invalid map cache item", ErrInvariant)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM map_provider").Scan(&current); err != nil {
			return err
		}
		if current != revision {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO map_cache VALUES(?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET used_ns=excluded.used_ns", key, kind, contentType, data, time.Now().UnixNano()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM map_cache WHERE key IN (SELECT key FROM map_cache WHERE kind=? ORDER BY used_ns DESC,key LIMIT -1 OFFSET 256)", kind)
		return err
	})
}
