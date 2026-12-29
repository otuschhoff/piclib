package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/storage"

	"modernc.org/sqlite"
)

var (
	ErrClosed    = errors.New("catalog is closed")
	ErrBusy      = errors.New("catalog writer queue is full")
	ErrConflict  = errors.New("catalog revision conflict")
	ErrNotFound  = errors.New("catalog record not found")
	ErrInvariant = errors.New("catalog invariant violation")
)

const operationTimeout = 15 * time.Second
const projectionMaintenanceTimeout = 2 * time.Minute

type Store struct {
	changesMu       sync.Mutex
	subscribers     map[*changeSubscriber]struct{}
	catalogClock    int64
	statisticsClock int64
	mu              sync.RWMutex
	db              *sql.DB
	lock            *storage.LibraryLock
	closed          bool
	writers         chan struct{}
	queue           chan struct{}
	thumbnailWrites chan struct{}
	thumbnailRoot   *os.Root
}

type Info struct {
	UUID            string
	SchemaVersion   int
	Timezone        string
	Revision        int64
	PrivacyRevision int64
}

func Open(ctx context.Context, root string) (_ *Store, result error) {
	requestContext := ctx
	ctx, cancel := context.WithTimeout(ctx, projectionMaintenanceTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	lock, err := storage.LockLibrary(absolute)
	if err != nil {
		return nil, err
	}
	var db *sql.DB
	var thumbnailRoot *os.Root
	defer func() {
		if result != nil {
			if thumbnailRoot != nil {
				result = errors.Join(result, thumbnailRoot.Close())
			}
			if db != nil {
				result = errors.Join(result, db.Close())
			}
			result = errors.Join(result, lock.Close())
		}
	}()
	if err := checkLocalFilesystem(absolute); err != nil {
		return nil, err
	}
	path := filepath.Join(absolute, "catalog.sqlite")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		if err := file.Close(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("reserve catalog: %w", err)
	}
	var catalogSize int64
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		info, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			return nil, fmt.Errorf("catalog and SQLite companions must be private regular files, not symlinks")
		}
		if err := checkCatalogFile(info); err != nil {
			return nil, err
		}
		if suffix == "" {
			catalogSize = info.Size()
		}
	}
	if catalogSize > 0 {
		if err := preflight(ctx, path); err != nil {
			return nil, fmt.Errorf("catalog preflight: %w", err)
		}
	}
	db, err = storage.Open(path)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db, migrationNames); err != nil {
		return nil, fmt.Errorf("catalog migrations: %w", err)
	}
	thumbnailRoot, err = openThumbnailDirectory(absolute)
	if err != nil {
		return nil, fmt.Errorf("open thumbnail cache directory: %w", err)
	}
	store := &Store{db: db, lock: lock, writers: make(chan struct{}, 1), queue: make(chan struct{}, 16), thumbnailWrites: make(chan struct{}, 4), thumbnailRoot: thumbnailRoot}
	if err := store.migrateThumbnailCache(ctx); err != nil {
		return nil, fmt.Errorf("catalog thumbnail cache ownership: %w", err)
	}
	cancel()
	// Bulk cache migration is restart-safe and bounded per image, rather than
	// forcing large libraries through repeated two-minute startup attempts.
	if err := store.migrateThumbnailPayloads(requestContext); err != nil {
		return nil, fmt.Errorf("catalog thumbnail disk migration (safe to restart): %w", err)
	}
	ctx, finishCancel := context.WithTimeout(requestContext, projectionMaintenanceTimeout)
	defer finishCancel()
	if err := store.reconcileThumbnailFiles(ctx); err != nil {
		return nil, fmt.Errorf("catalog thumbnail disk reconciliation: %w", err)
	}
	// Schema upgrades backfill derived indexes once; normal catalog writes keep
	// the five-second budget and refresh only the transaction's affected photos.
	if err := store.writeTimeout(ctx, projectionMaintenanceTimeout, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		return nil, fmt.Errorf("catalog view backfill: %w", err)
	}
	libraryInfo, err := store.Info(ctx)
	if err != nil {
		return nil, fmt.Errorf("catalog library identity: %w", err)
	}
	if _, err := validateZone(libraryInfo.Timezone); err != nil {
		return nil, fmt.Errorf("catalog library timezone: %w", err)
	}
	if err := store.ReconcileCounters(ctx, HighWater{}); err != nil {
		return nil, err
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		return nil, errors.Join(fmt.Errorf("catalog integrity: %s", integrity), err)
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	hasViolation := rows.Next()
	checkErr := errors.Join(rows.Err(), rows.Close())
	if hasViolation || checkErr != nil {
		return nil, errors.Join(ErrInvariant, fmt.Errorf("catalog foreign-key check failed"), checkErr)
	}
	if err := store.refreshRootVolumes(ctx); err != nil {
		return nil, fmt.Errorf("catalog source volume bindings: %w", err)
	}
	if err := store.backfillFilenameDates(ctx); err != nil {
		return nil, fmt.Errorf("catalog filename capture date backfill: %w", err)
	}
	return store, nil
}

func preflight(ctx context.Context, path string) (result error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(3000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	return checkIdentity(ctx, db)
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.changesMu.Lock()
	clear(s.subscribers)
	s.changesMu.Unlock()
	return errors.Join(s.db.Close(), s.thumbnailRoot.Close(), s.lock.Close())
}

func (s *Store) read(ctx context.Context, fn func(context.Context, *sql.DB) error) error {
	return s.readTimeout(ctx, operationTimeout, fn)
}

func (s *Store) readTimeout(ctx context.Context, timeout time.Duration, fn func(context.Context, *sql.DB) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkAuthority(ctx, s.db); err != nil {
		return catalogError(err)
	}
	if err := fn(ctx, s.db); err != nil {
		if ctx.Err() != nil {
			return catalogError(errors.Join(err, ctx.Err()))
		}
		return catalogError(err)
	}
	return nil
}

func (s *Store) write(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	return s.writeTimeout(ctx, operationTimeout, fn)
}

func (s *Store) writeTimeout(ctx context.Context, timeout time.Duration, fn func(context.Context, *sql.Tx) error) (result error) {
	return s.writeWithAdmission(ctx, timeout, true, fn)
}

func (s *Store) tryWrite(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	return s.writeWithAdmission(ctx, operationTimeout, false, fn)
}

func (s *Store) writeWithAdmission(ctx context.Context, timeout time.Duration, wait bool, fn func(context.Context, *sql.Tx) error) (result error) {
	var changes ChangeKind
	ctx = context.WithValue(ctx, transactionChangesKey{}, &changes)
	requestContext := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if requestContext.Err() == nil && ctx.Err() == context.DeadlineExceeded && errors.Is(result, context.DeadlineExceeded) {
			result = errors.Join(ErrBusy, result)
		}
	}()
	select {
	case s.queue <- struct{}{}:
		defer func() { <-s.queue }()
	default:
		return ErrBusy
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if wait {
		select {
		case s.writers <- struct{}{}:
		case <-ctx.Done():
			if requestContext.Err() == nil {
				return ErrBusy
			}
			return ctx.Err()
		}
	} else {
		select {
		case s.writers <- struct{}{}:
		default:
			return ErrBusy
		}
	}
	defer func() { <-s.writers }()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := checkAuthority(ctx, tx); err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := fn(ctx, tx); err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := auditAuthority(ctx, tx); err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := refreshTagProjection(ctx, tx); err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := refreshPhotoViews(ctx, tx); err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, rollback(tx))
	}
	catalogClock, statisticsClock, err := readChangeClocks(ctx, tx)
	if err != nil {
		return catalogError(errors.Join(err, rollback(tx)))
	}
	if err := tx.Commit(); err != nil {
		return catalogError(errors.Join(err, ctx.Err(), rollback(tx)))
	}
	if catalogClock != s.catalogClock {
		changes |= ChangeCatalog
	}
	if statisticsClock != s.statisticsClock {
		changes |= ChangeStatistics
	}
	s.catalogClock, s.statisticsClock = catalogClock, statisticsClock
	s.publishChanges(changes)
	if err := s.drainThumbnailDeletions(ctx); err != nil {
		slog.Warn("thumbnail file cleanup deferred; durable queue retained for retry", "error", err)
	}
	return nil
}

func catalogError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errors.Join(ErrNotFound, err)
	}
	var sqliteError *sqlite.Error
	if errors.As(err, &sqliteError) && sqliteError.Code()&0xff == 19 {
		return errors.Join(ErrInvariant, err)
	}
	return err
}

func (s *Store) Info(ctx context.Context) (Info, error) {
	var info Info
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, "SELECT uuid,timezone,revision,privacy_revision FROM library_info WHERE singleton=1").Scan(&info.UUID, &info.Timezone, &info.Revision, &info.PrivacyRevision); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&info.SchemaVersion)
	})
	return info, err
}

func (s *Store) Backup(ctx context.Context, destination string) error {
	if !privateAccess(ctx) {
		return ErrForbidden
	}
	return s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := storage.Backup(ctx, db, destination); err != nil {
			return err
		}
		return scrubRemoteSnapshot(ctx, destination)
	})
}

type HighWater struct {
	Photos, Versions, Representations, FileInstances int64
	Tags, TagHistory                                 int64
}

// ReconcileCounters accepts additional published IDs recovered from manifests or history.
// It never lowers either the durable sequence or the largest restored row ID.
func (s *Store) ReconcileCounters(ctx context.Context, water HighWater) error {
	values := []struct {
		table string
		high  int64
	}{
		{"photos", water.Photos}, {"photo_versions", water.Versions},
		{"representations", water.Representations}, {"file_instances", water.FileInstances},
		{"tags", water.Tags}, {"tag_history", water.TagHistory},
	}
	for _, value := range values {
		if value.high < 0 {
			return fmt.Errorf("negative high-water counter for %s", value.table)
		}
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, value := range values {
			var high int64
			if err := tx.QueryRowContext(ctx, "SELECT max(coalesce((SELECT seq FROM sqlite_sequence WHERE name=?),0),coalesce(max(id),0),?) FROM "+value.table, value.table, value.high).Scan(&high); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name=?", value.table); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO sqlite_sequence(name,seq) VALUES(?,?)", value.table, high); err != nil {
				return err
			}
		}
		return nil
	})
}
