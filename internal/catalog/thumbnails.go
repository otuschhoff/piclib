package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"piclib/internal/source"
)

const ThumbnailRecipe = "orientation-320-jpeg90-v2:" + ScanPipeline
const ThumbnailDerivative = "thumbnail"
const PreviewDerivative = "preview-1280-jpeg90-v1"

func ThumbnailSourceRevision(file ObservedFile) string {
	data, _ := json.Marshal(struct {
		Signature    source.Signature
		Hash, Recipe string
	}{file.Signature, file.SHA256, ThumbnailRecipe})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func ThumbnailCacheKey(id ID, revision, kind string) string {
	hash := sha256.Sum256([]byte(string(id) + ":" + revision + ":" + kind))
	return hex.EncodeToString(hash[:])
}

func (s *Store) CachedFileThumbnail(ctx context.Context, file ObservedFile, revision, kind, key string) (jpeg []byte, provenance string, err error) {
	var linked bool
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, `SELECT jpeg,provenance,EXISTS(
			SELECT 1 FROM thumbnail_cache_files f WHERE f.cache_key=c.cache_key AND f.file_id=? AND f.source_revision=? AND f.kind=?)
			FROM thumbnail_cache c WHERE cache_key=?`, file.ID, revision, kind, key).Scan(&jpeg, &provenance, &linked)
	})
	if err != nil {
		return
	}
	if !linked {
		err = s.CacheFileThumbnail(ctx, file, revision, kind, key, jpeg, provenance)
	} else if kind != ThumbnailDerivative {
		err = s.touchThumbnail(ctx, key)
	}
	return
}

func (s *Store) CacheFileThumbnail(ctx context.Context, file ObservedFile, revision, kind, key string, jpeg []byte, provenance string) error {
	if !canonicalHash(key) || !canonicalHash(revision) || key != ThumbnailCacheKey(file.ID, revision, kind) ||
		revision != ThumbnailSourceRevision(file) || (kind != ThumbnailDerivative && kind != PreviewDerivative) ||
		len(jpeg) == 0 || len(jpeg) > 2<<20 {
		return ErrInvariant
	}
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, err := scanObserved(tx.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND p.deleted=0 AND f.status IN ('present','offline')", file.ID))
		if err != nil {
			return err
		}
		if current.Revision != file.Revision || current.PhotoID != file.PhotoID || current.RootID != file.RootID ||
			current.RepresentationID != file.RepresentationID || ThumbnailSourceRevision(current) != revision {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
			SELECT cache_key FROM thumbnail_cache_files WHERE file_id=? AND kind=? AND cache_key!=?)`, file.ID, kind, key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO thumbnail_cache(cache_key,jpeg,provenance,accessed_ns) VALUES(?,?,?,?)
			ON CONFLICT(cache_key) DO NOTHING`, key, jpeg, provenance, time.Now().UnixNano()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO thumbnail_cache_files(cache_key,file_id,source_revision,kind)
			VALUES(?,?,?,?) ON CONFLICT(cache_key) DO NOTHING`, key, file.ID, revision, kind); err != nil {
			return err
		}
		if kind == ThumbnailDerivative {
			return nil
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
			SELECT c.cache_key FROM thumbnail_cache_files f JOIN thumbnail_cache c ON c.cache_key=f.cache_key
			WHERE f.kind=? ORDER BY c.accessed_ns DESC,c.cache_key LIMIT -1 OFFSET 64)`, PreviewDerivative)
		return err
	})
}

func (s *Store) DeleteFileThumbnails(ctx context.Context, file ID, revision string) error {
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
			SELECT cache_key FROM thumbnail_cache_files WHERE file_id=? AND source_revision=?)`, file, revision)
		return err
	})
}

func (s *Store) CachedThumbnail(ctx context.Context, key string) (jpeg []byte, provenance string, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT jpeg,provenance FROM thumbnail_cache WHERE cache_key=?", key).Scan(&jpeg, &provenance)
	})
	if err == nil {
		err = s.touchThumbnail(ctx, key)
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
		return pruneThumbnailPreviews(ctx, tx)
	})
}

func (s *Store) touchThumbnail(ctx context.Context, key string) error {
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE thumbnail_cache SET accessed_ns=? WHERE cache_key=?", time.Now().UnixNano(), key)
		return err
	})
}

func pruneThumbnailPreviews(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
		SELECT c.cache_key FROM thumbnail_cache c WHERE NOT EXISTS(
			SELECT 1 FROM thumbnail_cache_files f WHERE f.cache_key=c.cache_key AND f.kind='thumbnail')
		ORDER BY accessed_ns DESC,cache_key LIMIT -1 OFFSET 64)`)
	return err
}

func (s *Store) migrateThumbnailCache(ctx context.Context) error {
	return s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT cache_key FROM thumbnail_cache WHERE cache_key NOT IN (SELECT cache_key FROM thumbnail_cache_files)")
		if err != nil {
			return err
		}
		keys := map[string]bool{}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				return errors.Join(err, rows.Close())
			}
			keys[key] = true
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(keys) == 0 {
			return nil
		}
		rows, err = tx.QueryContext(ctx, `SELECT f.id,o.signature,o.sha256 FROM file_instances f
			JOIN file_observations o ON o.file_id=f.id JOIN representations r ON r.id=f.representation_id
			JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
			WHERE p.deleted=0 AND f.status IN ('present','offline')`)
		if err != nil {
			return err
		}
		type binding struct {
			key, revision, kind string
			file                ID
		}
		var bindings []binding
		for len(keys) > 0 && rows.Next() {
			var file ObservedFile
			var signature string
			if err := rows.Scan(&file.ID, &signature, &file.SHA256); err != nil {
				return errors.Join(err, rows.Close())
			}
			if err := json.Unmarshal([]byte(signature), &file.Signature); err != nil {
				return errors.Join(err, rows.Close())
			}
			revision := ThumbnailSourceRevision(file)
			for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
				key := ThumbnailCacheKey(file.ID, revision, kind)
				if keys[key] {
					bindings = append(bindings, binding{key: key, file: file.ID, revision: revision, kind: kind})
					delete(keys, key)
				}
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, b := range bindings {
			if _, err := tx.ExecContext(ctx, "INSERT INTO thumbnail_cache_files VALUES(?,?,?,?)", b.key, b.file, b.revision, b.kind); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM thumbnail_cache WHERE cache_key NOT IN (SELECT cache_key FROM thumbnail_cache_files)")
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
