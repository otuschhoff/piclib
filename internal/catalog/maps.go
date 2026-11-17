package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type MapProvider struct {
	Revision                      int64
	Tiles, Geocoder, Attribution  string
	TilesEnabled, GeocoderEnabled bool
}

type SavedPlace struct {
	Label               string
	Latitude, Longitude float64
}

func (s *Store) SavedPlaces(ctx context.Context, query string) (out []SavedPlace, err error) {
	query = strings.TrimSpace(query)
	if query == "" || !text(query, 256) {
		return nil, fmt.Errorf("%w: place query requires 1-256 UTF-8 bytes", ErrInvariant)
	}
	out = []SavedPlace{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT pv.place,pv.latitude,pv.longitude
FROM photo_views pv JOIN photos p ON p.id=pv.photo_id
WHERE p.deleted=0 AND (p.private=0 OR ?) AND pv.location_state='located'
AND trim(pv.place)!='' AND instr(lower(pv.place),lower(?))>0
ORDER BY pv.place COLLATE NOCASE,pv.place,pv.latitude,pv.longitude LIMIT 20`, privateAccess(ctx), query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var place SavedPlace
			if err := rows.Scan(&place.Label, &place.Latitude, &place.Longitude); err != nil {
				return err
			}
			out = append(out, place)
		}
		return rows.Err()
	})
	return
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
