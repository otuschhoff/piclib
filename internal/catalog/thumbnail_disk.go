package catalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func openThumbnailDirectory(library string) (*os.Root, error) {
	dir := filepath.Join(library, "cache")
	err := os.Mkdir(dir, 0700)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err == nil {
		parent, err := os.Open(library)
		if err != nil {
			return nil, err
		}
		if err := errors.Join(parent.Sync(), parent.Close()); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, fmt.Errorf("thumbnail cache must be a private directory, not a symlink")
	}
	return os.OpenRoot(dir)
}

func thumbnailPath(key, kind string) (string, error) {
	if !canonicalHash(key) || (kind != ThumbnailDerivative && kind != PreviewDerivative) {
		return "", fmt.Errorf("%w: invalid thumbnail cache key or kind %q", ErrInvariant, kind)
	}
	dir := "thumbnails"
	if kind == PreviewDerivative {
		dir = "previews"
	}
	return path.Join(dir, key[:2], key+".jpg"), nil
}

func (s *Store) thumbnailDirectory(name string) error {
	for _, dir := range []string{path.Dir(path.Dir(name)), path.Dir(name)} {
		err := s.thumbnailRoot.Mkdir(dir, 0700)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err == nil {
			if err := s.syncThumbnailDirectory(path.Dir(dir)); err != nil {
				return err
			}
		}
		info, err := s.thumbnailRoot.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode().Perm() != 0700 {
			return fmt.Errorf("thumbnail cache shard must be a private directory, not a symlink")
		}
	}
	return nil
}

func (s *Store) syncThumbnailDirectory(dir string) error {
	directory, err := s.thumbnailRoot.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (s *Store) writeThumbnailFile(ctx context.Context, key, kind string, jpeg []byte) (digest string, result error) {
	name, err := thumbnailPath(key, kind)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.thumbnailDirectory(name); err != nil {
		return "", err
	}
	var token [16]byte
	rand.Read(token[:])
	temp := path.Join(path.Dir(name), ".tmp-"+hex.EncodeToString(token[:]))
	file, err := s.thumbnailRoot.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if err := s.thumbnailRoot.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	_, writeErr := file.Write(jpeg)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.thumbnailRoot.Rename(temp, name); err != nil {
		return "", err
	}
	if err := s.syncThumbnailDirectory(path.Dir(name)); err != nil {
		return "", err
	}
	hash := sha256.Sum256(jpeg)
	return hex.EncodeToString(hash[:]), nil
}

func (s *Store) readThumbnailFile(key, kind, digest string, size int64) (data []byte, result error) {
	name, err := thumbnailPath(key, kind)
	if err != nil {
		return nil, err
	}
	info, err := s.thumbnailRoot.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, fmt.Errorf("%w: thumbnail cache payload must be a private regular file", ErrInvariant)
	}
	if size <= 0 || size > 2<<20 || info.Size() != size {
		return nil, fmt.Errorf("%w: thumbnail cache payload size mismatch", ErrNotFound)
	}
	file, err := s.thumbnailRoot.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	current, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, current) {
		return nil, fmt.Errorf("%w: thumbnail cache payload changed while opening", ErrConflict)
	}
	data, err = io.ReadAll(io.LimitReader(file, size+1))
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != size || hex.EncodeToString(hash[:]) != digest {
		return nil, fmt.Errorf("%w: thumbnail cache payload checksum mismatch", ErrNotFound)
	}
	return data, nil
}

// The writer gate remains held after commit, so cleanup cannot unlink a
// replacement published concurrently for the same deterministic key.
func (s *Store) drainThumbnailDeletions(ctx context.Context) error {
	for {
		count, err := s.drainThumbnailDeletionBatch(ctx)
		if err != nil || count == 0 {
			return err
		}
	}
}

func (s *Store) drainThumbnailDeletionBatch(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT cache_key,kind FROM thumbnail_cache_deletions LIMIT 256")
	if err != nil {
		return 0, err
	}
	type deletion struct{ key, kind string }
	var pending []deletion
	for rows.Next() {
		var d deletion
		if err := rows.Scan(&d.key, &d.kind); err != nil {
			return 0, errors.Join(err, rows.Close())
		}
		pending = append(pending, d)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	for _, d := range pending {
		var retained bool
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM thumbnail_cache WHERE cache_key=? AND kind=?)", d.key, d.kind).Scan(&retained); err != nil {
			return 0, err
		}
		if !retained {
			name, err := thumbnailPath(d.key, d.kind)
			if err != nil {
				return 0, err
			}
			if err := s.thumbnailRoot.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return 0, err
			}
			if err := s.syncThumbnailDirectory(path.Dir(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return 0, err
			}
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM thumbnail_cache_deletions WHERE cache_key=? AND kind=?", d.key, d.kind); err != nil {
			return 0, err
		}
	}
	return len(pending), nil
}

func (s *Store) migrateThumbnailPayloads(ctx context.Context) error {
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache_legacy").Scan(&total); err != nil {
		return err
	}
	if total > 0 {
		slog.Info("moving legacy thumbnail payloads to disk cache", "files", total)
	}
	migrated := 0
	for {
		var key, kind string
		var jpeg []byte
		err := s.db.QueryRowContext(ctx, `SELECT l.cache_key,c.kind,l.jpeg FROM thumbnail_cache_legacy l
			JOIN thumbnail_cache c USING(cache_key) ORDER BY l.cache_key LIMIT 1`).Scan(&key, &kind, &jpeg)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
			digest, err := s.writeThumbnailFile(ctx, key, kind, jpeg)
			if err != nil {
				return fmt.Errorf("publish migrated thumbnail: %w", err)
			}
			if _, err := s.readThumbnailFile(key, kind, digest, int64(len(jpeg))); err != nil {
				return fmt.Errorf("verify migrated thumbnail: %w", err)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE thumbnail_cache SET sha256=? WHERE cache_key=?", digest, key); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "DELETE FROM thumbnail_cache_legacy WHERE cache_key=?", key)
			return err
		}); err != nil {
			return err
		}
		migrated++
		if migrated%256 == 0 {
			slog.Info("thumbnail disk migration progress", "migrated", migrated, "total", total)
		}
	}
	if migrated > 0 {
		slog.Info("thumbnail payloads moved to disk cache", "files", migrated)
	}
	return nil
}

// Runs before the store is exposed; never opens source photographs.
func (s *Store) reconcileThumbnailFiles(ctx context.Context) error {
	return s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT cache_key,kind,bytes FROM thumbnail_cache")
		if err != nil {
			return err
		}
		type entry struct {
			key  string
			size int64
		}
		missing := map[string]entry{}
		for rows.Next() {
			var key, kind string
			var size int64
			if err := rows.Scan(&key, &kind, &size); err != nil {
				return errors.Join(err, rows.Close())
			}
			name, err := thumbnailPath(key, kind)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			missing[name] = entry{key, size}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		visit := func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if (name == "thumbnails" || name == "previews") && errors.Is(walkErr, os.ErrNotExist) {
					return nil
				}
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: symlink in thumbnail cache", ErrInvariant)
			}
			if d.IsDir() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				if info.Mode().Perm() != 0700 {
					return fmt.Errorf("%w: thumbnail cache directory must be private", ErrInvariant)
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			e, ok := missing[name]
			if ok && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() == e.size {
				delete(missing, name)
				return nil
			}
			if !strings.HasSuffix(name, ".jpg") && !strings.HasPrefix(path.Base(name), ".tmp-") {
				return fmt.Errorf("%w: unexpected thumbnail cache entry", ErrInvariant)
			}
			return s.thumbnailRoot.Remove(name)
		}
		for _, dir := range []string{"thumbnails", "previews"} {
			if err := fs.WalkDir(s.thumbnailRoot.FS(), dir, visit); err != nil {
				return err
			}
		}
		if len(missing) > 0 {
			slog.Warn("missing or damaged thumbnail cache files invalidated", "files", len(missing))
		}
		for _, e := range missing {
			if _, err := tx.ExecContext(ctx, "DELETE FROM thumbnail_cache WHERE cache_key=?", e.key); err != nil {
				return err
			}
		}
		return nil
	})
}
