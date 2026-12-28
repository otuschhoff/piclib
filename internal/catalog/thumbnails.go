package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

const ThumbnailRecipe = "orientation-320-jpeg90-v3:" + ScanPipeline
const ThumbnailDerivative = "thumbnail"
const PreviewDerivative = "preview-1280-jpeg90-v1"

type ThumbnailCandidate struct {
	FileID   ID
	Revision string
}

// ThumbnailCandidates advances through all eligible observations, including
// cached pages, so old recipes and files added outside scanning are discovered.
func (s *Store) ThumbnailCandidates(ctx context.Context, after ID) (files []ThumbnailCandidate, next ID, err error) {
	var cursor any = int64(0)
	if after != "" {
		cursor = after
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT f.id,o.signature,o.sha256,coalesce(c.source_revision,''),`+orientationExpression+observedJoin+`
			JOIN photos p ON p.id=v.photo_id
			JOIN authorized_roots a ON a.root_id=f.root_id AND a.active=1
			LEFT JOIN thumbnail_cache_files c ON c.file_id=f.id AND c.kind='thumbnail'
			WHERE f.id>? AND p.deleted=0 AND f.status IN ('present','offline')
			ORDER BY f.id LIMIT 256`, cursor)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var file ObservedFile
			var signature, cachedRevision string
			if err := rows.Scan(&file.ID, &signature, &file.SHA256, &cachedRevision, &file.Orientation); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(signature), &file.Signature); err != nil {
				return err
			}
			next = file.ID
			if revision := ThumbnailSourceRevision(file); cachedRevision != revision {
				files = append(files, ThumbnailCandidate{file.ID, revision})
			}
		}
		return rows.Err()
	})
	return
}

func (s *Store) ThumbnailBackgroundBusy(ctx context.Context) (busy bool, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE state IN ('running','cancel_requested'))").Scan(&busy)
	})
	return
}

func ThumbnailSourceRevision(file ObservedFile) string {
	data, _ := json.Marshal(struct {
		Signature    source.Signature
		Hash, Recipe string
		Orientation  int `json:",omitempty"`
	}{file.Signature, file.SHA256, ThumbnailRecipe, file.Orientation})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func ThumbnailCacheKey(id ID, revision, kind string) string {
	hash := sha256.Sum256([]byte(string(id) + ":" + revision + ":" + kind))
	return hex.EncodeToString(hash[:])
}

func (s *Store) CachedFileThumbnail(ctx context.Context, file ObservedFile, revision, kind, key string) (jpeg []byte, provenance string, err error) {
	var linked bool
	var digest, storedKind string
	var size int64
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireFileAccess(ctx, db, file.ID); err != nil {
			return err
		}
		if err := db.QueryRowContext(ctx, `SELECT bytes,sha256,kind,provenance,EXISTS(
			SELECT 1 FROM thumbnail_cache_files f WHERE f.cache_key=c.cache_key AND f.file_id=? AND f.source_revision=? AND f.kind=?)
			FROM thumbnail_cache c WHERE cache_key=?`, file.ID, revision, kind, key).Scan(&size, &digest, &storedKind, &provenance, &linked); err != nil {
			return err
		}
		var err error
		jpeg, err = s.readThumbnailFile(key, storedKind, digest, size)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) && digest != "" {
			if cleanupErr := s.invalidateBrokenThumbnail(ctx, key, digest); cleanupErr != nil {
				err = cleanupErr
			}
		}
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
	if kind != ThumbnailDerivative && kind != PreviewDerivative {
		return fmt.Errorf("%w: unsupported thumbnail derivative kind %q", ErrInvariant, kind)
	}
	if !canonicalHash(key) || !canonicalHash(revision) || key != ThumbnailCacheKey(file.ID, revision, kind) || revision != ThumbnailSourceRevision(file) {
		return fmt.Errorf("%w: thumbnail cache key or revision mismatch for file %s (%s)", ErrInvariant, file.ID, kind)
	}
	if len(jpeg) == 0 || len(jpeg) > 2<<20 {
		return fmt.Errorf("%w: rendered %s JPEG for file %s out of bounds (%d bytes; max 2 MiB)", ErrInvariant, kind, file.ID, len(jpeg))
	}
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, file.ID); err != nil {
			return err
		}
		current, err := scanObserved(tx.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND p.deleted=0 AND f.status IN ('present','offline')", file.ID))
		if err != nil {
			return err
		}
		if current.Revision != file.Revision || current.PhotoID != file.PhotoID || current.RootID != file.RootID ||
			current.RepresentationID != file.RepresentationID || ThumbnailSourceRevision(current) != revision {
			return ErrConflict
		}
		digest, err := s.writeThumbnailFile(ctx, key, kind, jpeg)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
			SELECT cache_key FROM thumbnail_cache_files WHERE file_id=? AND kind=? AND cache_key!=?)`, file.ID, kind, key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO thumbnail_cache(cache_key,bytes,sha256,provenance,accessed_ns,kind) VALUES(?,?,?,?,?,?)
			ON CONFLICT(cache_key) DO UPDATE SET bytes=excluded.bytes,sha256=excluded.sha256,
			provenance=excluded.provenance,accessed_ns=excluded.accessed_ns,kind=excluded.kind`,
			key, len(jpeg), digest, provenance, time.Now().UnixNano(), kind); err != nil {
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
		if err := requireFileAccess(ctx, tx, file); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM thumbnail_cache WHERE cache_key IN (
			SELECT cache_key FROM thumbnail_cache_files WHERE file_id=? AND source_revision=?)`, file, revision)
		return err
	})
}

func (s *Store) CachedThumbnail(ctx context.Context, key string) (jpeg []byte, provenance string, err error) {
	var digest, kind string
	var size int64
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if !privateAccess(ctx) {
			var allowed bool
			if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM thumbnail_cache_files c JOIN file_instances f ON f.id=c.file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE c.cache_key=? AND p.private=0 AND p.deleted=0) AND NOT EXISTS(SELECT 1 FROM thumbnail_cache_files c JOIN file_instances f ON f.id=c.file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE c.cache_key=? AND p.private=1)`, key, key).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return ErrNotFound
			}
		}
		if err := db.QueryRowContext(ctx, "SELECT bytes,sha256,kind,provenance FROM thumbnail_cache WHERE cache_key=?", key).Scan(&size, &digest, &kind, &provenance); err != nil {
			return err
		}
		var err error
		jpeg, err = s.readThumbnailFile(key, kind, digest, size)
		return err
	})
	if err == nil {
		err = s.touchThumbnail(ctx, key)
	} else if errors.Is(err, ErrNotFound) && digest != "" {
		if cleanupErr := s.invalidateBrokenThumbnail(ctx, key, digest); cleanupErr != nil {
			err = cleanupErr
		}
	}
	return
}
func (s *Store) CacheThumbnail(ctx context.Context, key string, jpeg []byte, provenance string) error {
	if !canonicalHash(key) {
		return fmt.Errorf("%w: invalid thumbnail cache key", ErrInvariant)
	}
	if len(jpeg) == 0 || len(jpeg) > 2<<20 {
		return fmt.Errorf("%w: rendered thumbnail JPEG out of bounds (%d bytes; max 2 MiB)", ErrInvariant, len(jpeg))
	}
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		digest, err := s.writeThumbnailFile(ctx, key, ThumbnailDerivative, jpeg)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO thumbnail_cache(cache_key,bytes,sha256,provenance,accessed_ns,kind) VALUES(?,?,?,?,?,?)
			ON CONFLICT(cache_key) DO UPDATE SET bytes=excluded.bytes,sha256=excluded.sha256,
			provenance=excluded.provenance,accessed_ns=excluded.accessed_ns,kind=excluded.kind`,
			key, len(jpeg), digest, provenance, time.Now().UnixNano(), ThumbnailDerivative); err != nil {
			return err
		}
		return pruneThumbnailPreviews(ctx, tx)
	})
}

func (s *Store) invalidateBrokenThumbnail(ctx context.Context, key, digest string) error {
	return s.thumbnailWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var current, kind string
		var size int64
		err := tx.QueryRowContext(ctx, "SELECT sha256,kind,bytes FROM thumbnail_cache WHERE cache_key=?", key).Scan(&current, &kind, &size)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if current != digest {
			return nil
		}
		if _, err := s.readThumbnailFile(key, kind, current, size); err == nil {
			return nil
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		slog.Warn("missing or damaged thumbnail cache payload invalidated", "cache_key", key)
		_, err = tx.ExecContext(ctx, "DELETE FROM thumbnail_cache WHERE cache_key=? AND sha256=?", key, digest)
		return err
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
			var kind, digest string
			var size int64
			if err := tx.QueryRowContext(ctx, "SELECT kind,sha256,bytes FROM thumbnail_cache WHERE cache_key=?", b.key).Scan(&kind, &digest, &size); err != nil {
				return err
			}
			if kind != b.kind && digest != "" {
				jpeg, err := s.readThumbnailFile(b.key, kind, digest, size)
				if err != nil {
					return err
				}
				if _, err := s.writeThumbnailFile(ctx, b.key, b.kind, jpeg); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE thumbnail_cache SET kind=? WHERE cache_key=?", b.kind, b.key); err != nil {
				return err
			}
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
		if err := requirePhotoAccess(ctx, db, photo); err != nil {
			return err
		}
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
