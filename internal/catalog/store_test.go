package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/storage"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "library")
	store, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, root
}

func testGraph(t *testing.T, store *Store) (Photo, Version, Representation, Root, FileInstance) {
	t.Helper()
	ctx := context.Background()
	photo, err := store.CreatePhoto(ctx, "Olympus sunset")
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.AddVersion(ctx, photo.ID, photo.Revision, 1, "Camera original")
	if err != nil {
		t.Fatal(err)
	}
	representation, err := store.AddRepresentation(ctx, version.ID, version.Revision, Representation{Role: "original", Format: "jpeg", Width: 1024, Height: 768})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.AddRoot(ctx, Root{Path: filepath.Join(t.TempDir(), "source"), Kind: "reference", CaseSensitive: false, Normalization: "NFC"})
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.AddFile(ctx, representation.ID, representation.Revision, FileInstance{RootID: root.ID, RelativePath: "2020/camera.JPG", Status: "present", SizeBytes: 1234})
	if err != nil {
		t.Fatal(err)
	}
	return photo, version, representation, root, file
}

func TestCatalogMigrationsRestartAndBackup(t *testing.T) {
	ctx := context.Background()
	store, root := testStore(t)
	info, err := store.Info(ctx)
	if err != nil || info.SchemaVersion != len(migrationNames) || len(info.UUID) != 36 || info.UUID[14] != '4' || info.Timezone != "UTC" {
		t.Fatalf("initial identity: %+v %v", info, err)
	}
	photo, version, representation, source, file := testGraph(t, store)
	for _, id := range []ID{photo.ID, version.ID, representation.ID, file.ID} {
		if id != "1" {
			t.Fatalf("counters are not independent: %s", id)
		}
	}
	if err := store.UpdateFileLocation(ctx, file.ID, 1, source.ID, "2021/renamed.JPG"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePhoto(ctx, photo.ID, 2, "Edited title"); err != nil {
		t.Fatal(err)
	}
	backupRoot := filepath.Join(t.TempDir(), "restored")
	if err := os.Mkdir(backupRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupRoot, "catalog.sqlite")
	if err := store.Backup(ctx, backupPath); err != nil {
		t.Fatal(err)
	}
	if err := store.Backup(ctx, backupPath); err == nil {
		t.Fatal("overwrote backup")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored, err := Open(ctx, backupRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for _, candidate := range []*Store{reopened, restored} {
		gotInfo, err := candidate.Info(ctx)
		if err != nil || gotInfo != info {
			t.Fatalf("identity changed across restart/backup: %+v %v", gotInfo, err)
		}
		gotPhoto, err := candidate.Photo(ctx, photo.ID)
		if err != nil || gotPhoto.ID != photo.ID || gotPhoto.Revision != 3 || gotPhoto.Description != "Edited title" || gotPhoto.PreferredVersion == nil || *gotPhoto.PreferredVersion != version.ID {
			t.Fatalf("lost photo identity/ownership: %+v %v", gotPhoto, err)
		}
		gotVersion, err := candidate.Version(ctx, version.ID)
		if err != nil || gotVersion.PhotoID != photo.ID || gotVersion.PreferredRepresentation == nil || *gotVersion.PreferredRepresentation != representation.ID {
			t.Fatalf("lost version relationships: %+v %v", gotVersion, err)
		}
		gotRepresentation, err := candidate.Representation(ctx, representation.ID)
		if err != nil || gotRepresentation.VersionID != version.ID || gotRepresentation.Revision != 2 {
			t.Fatalf("lost representation: %+v %v", gotRepresentation, err)
		}
		gotFile, err := candidate.File(ctx, file.ID)
		if err != nil || gotFile.ID != file.ID || gotFile.RelativePath != "2021/renamed.JPG" || gotFile.RootID != source.ID || gotFile.Revision != 2 {
			t.Fatalf("relocation lost file identity: %+v %v", gotFile, err)
		}
		next, err := candidate.CreatePhoto(ctx, "Next")
		if err != nil || next.ID != "2" {
			t.Fatalf("counter not preserved: %+v %v", next, err)
		}
	}
	stat, err := os.Stat(filepath.Join(root, "catalog.sqlite"))
	if err != nil || stat.Mode().Perm() != 0o600 {
		t.Fatalf("catalog permissions: %v %v", stat, err)
	}
	other, _ := testStore(t)
	otherInfo, err := other.Info(ctx)
	if err != nil || otherInfo.UUID == info.UUID {
		t.Fatal("independent libraries share UUID")
	}
}

func TestMigrationUpgradeFailureAndUnknownIdentity(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "library")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "catalog.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(ctx, tx, []byte("CREATE TABLE partial(id INTEGER); THIS IS INVALID;"), 1); err == nil {
		t.Fatal("invalid migration succeeded")
	}
	if err := rollback(tx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("migration left partial state: %d %v", count, err)
	}
	if err := migrate(ctx, db, migrationNames[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO photos(id,description) VALUES(1024,'pre-upgrade')"); err != nil {
		t.Fatal(err)
	}
	var uuid string
	if err := db.QueryRowContext(ctx, "SELECT uuid FROM library_info").Scan(&uuid); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Info(ctx)
	if err != nil || info.SchemaVersion != len(migrationNames) || info.UUID != uuid {
		t.Fatalf("upgrade lost identity: %+v %v", info, err)
	}
	photo, err := store.Photo(ctx, "100")
	if err != nil || photo.Description != "pre-upgrade" {
		t.Fatalf("upgrade lost photo: %+v %v", photo, err)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE schema_migrations SET checksum='damaged' WHERE version=1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if next, err := Open(ctx, root); err == nil {
		next.Close()
		t.Fatal("accepted altered migration history")
	}
	lock, err := storage.LockLibrary(root)
	if err != nil {
		t.Fatalf("failed open leaked lock: %v", err)
	}
	lock.Close()
	for _, sql := range []string{"CREATE TABLE unrelated(secret TEXT)", "PRAGMA application_id=1234", "PRAGMA user_version=999"} {
		t.Run(sql, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "unknown")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "catalog.sqlite")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			db, err := storage.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(sql); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if store, err := Open(ctx, root); err == nil {
				store.Close()
				t.Fatal("adopted unknown schema")
			}
			after, err := os.ReadFile(path)
			if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
				t.Fatalf("unknown catalog changed: %v", err)
			}
		})
	}
}

func TestConcurrentAllocationRollbackDeletionAndRestoration(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	var wg sync.WaitGroup
	ids := make(chan ID, 16)
	for range 16 {
		wg.Go(func() {
			photo, err := store.CreatePhoto(ctx, "concurrent")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- photo.ID
		})
	}
	wg.Wait()
	close(ids)
	unique := make(map[ID]bool)
	for id := range ids {
		if unique[id] {
			t.Fatalf("reused concurrent ID %s", id)
		}
		unique[id] = true
	}
	if len(unique) != 16 {
		t.Fatalf("lost concurrent allocations: %d", len(unique))
	}
	sentinel := errors.New("abort unpublished allocation")
	err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO photos(description) VALUES('rolled back')"); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	next, err := store.CreatePhoto(ctx, "published")
	if err != nil || next.ID != "h" {
		t.Fatalf("rollback consumed or published an unexpected ID: %+v %v", next, err)
	}
	if err := store.DeletePhoto(ctx, next.ID, next.Revision); err != nil {
		t.Fatal(err)
	}
	tombstone, err := store.Photo(ctx, next.ID)
	if err != nil || !tombstone.Deleted {
		t.Fatalf("missing tombstone: %+v %v", tombstone, err)
	}
	if err := store.ReconcileCounters(ctx, HighWater{Photos: 32767, Versions: 1023, Representations: 31, FileInstances: 31}); err != nil {
		t.Fatal(err)
	}
	photo, version, representation, _, file := testGraph(t, store)
	for _, pair := range [][2]ID{{photo.ID, "1000"}, {version.ID, "100"}, {representation.ID, "10"}, {file.ID, "10"}} {
		if pair[0] != pair[1] {
			t.Fatalf("restored counter: %s != %s", pair[0], pair[1])
		}
	}
	if err := store.ReconcileCounters(ctx, HighWater{Photos: -1}); err == nil {
		t.Fatal("accepted negative restoration counter")
	}
	if _, err := store.db.Exec("UPDATE sqlite_sequence SET seq=0 WHERE name='photos'"); err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCounters(ctx, HighWater{}); err != nil {
		t.Fatal(err)
	}
	photo, err = store.CreatePhoto(ctx, "after lowered restored sequence")
	if err != nil || photo.ID != "1001" {
		t.Fatalf("restored row high-water ignored: %+v %v", photo, err)
	}
	if err := store.ReconcileCounters(ctx, HighWater{Photos: math.MaxInt64}); err != nil {
		t.Fatal(err)
	}
	photo, err = store.CreatePhoto(ctx, "must overflow")
	if !errors.Is(err, ErrIDExhausted) || photo.ID != "" {
		t.Fatalf("exhausted ID space wrapped/published: %+v %v", photo, err)
	}
}

func TestAllocationBoundariesInEveryNamespace(t *testing.T) {
	for _, boundary := range []struct {
		high int64
		next ID
	}{{31, "10"}, {1023, "100"}, {32767, "1000"}} {
		t.Run(string(boundary.next), func(t *testing.T) {
			store, _ := testStore(t)
			if err := store.ReconcileCounters(context.Background(), HighWater{Photos: boundary.high, Versions: boundary.high, Representations: boundary.high, FileInstances: boundary.high, Tags: boundary.high, TagHistory: boundary.high}); err != nil {
				t.Fatal(err)
			}
			photo, version, representation, _, file := testGraph(t, store)
			tag, err := store.CreateTag(context.Background(), "boundary")
			if err != nil {
				t.Fatal(err)
			}
			history, err := store.TagHistory(context.Background(), tag.ID, "", 100)
			if err != nil || len(history.History) != 1 {
				t.Fatal(history, err)
			}
			for _, id := range []ID{photo.ID, version.ID, representation.ID, file.ID, tag.ID, history.History[0].ID} {
				if id != boundary.next {
					t.Fatalf("allocation crossed boundary incorrectly: %s != %s", id, boundary.next)
				}
			}
		})
	}
}

func TestConcurrentIndependentNamespaceAllocation(t *testing.T) {
	store, _ := testStore(t)
	results := make(chan [4]ID, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			photo, version, representation, _, file := testGraph(t, store)
			results <- [4]ID{photo.ID, version.ID, representation.ID, file.ID}
		})
	}
	workers.Wait()
	close(results)
	var sets [4]map[ID]bool
	for index := range sets {
		sets[index] = make(map[ID]bool)
	}
	for record := range results {
		for index, id := range record {
			if sets[index][id] {
				t.Fatalf("concurrent allocation reused %s in namespace %d", id, index)
			}
			sets[index][id] = true
		}
	}
	for index, set := range sets {
		if len(set) != 16 {
			t.Fatalf("lost records in namespace %d: %d", index, len(set))
		}
	}
}

func TestCatalogWriterBoundsCancellationAndClose(t *testing.T) {
	ctx := context.Background()
	store, root := testStore(t)
	if next, err := Open(ctx, root); err == nil {
		next.Close()
		t.Fatal("second owner opened catalog")
	}
	store.writers <- struct{}{}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.CreatePhoto(cancelled, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write: %v", err)
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := store.CreatePhoto(deadline, "timed out"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("writer wait ignored context: %v", err)
	}
	for range cap(store.queue) {
		store.queue <- struct{}{}
	}
	if _, err := store.CreatePhoto(ctx, "queue full"); !errors.Is(err, ErrBusy) {
		t.Fatalf("writer queue not bounded: %v", err)
	}
	for range cap(store.queue) {
		<-store.queue
	}
	<-store.writers
	inside, stop := context.WithCancel(ctx)
	if err := store.write(inside, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO photos(description) VALUES('cancelled before commit')"); err != nil {
			return err
		}
		stop()
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled transaction committed: %v", err)
	}
	photo, err := store.CreatePhoto(ctx, "after cancelled transaction")
	if err != nil || photo.ID != "1" {
		t.Fatalf("cancellation leaked an allocation/transaction: %+v %v", photo, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Info(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := store.CreatePhoto(ctx, "closed"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	cancelledRoot := filepath.Join(t.TempDir(), "untouched")
	if _, err := Open(cancelled, cancelledRoot); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(cancelledRoot); !os.IsNotExist(err) {
		t.Fatal("cancelled open created state")
	}
}

func TestCatalogRefusesUnsafeStateLocations(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"public-root", "root-symlink", "db-symlink", "db-hardlink", "sidecar-symlink", "public-db", "invalid-db", "lock-symlink"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "library")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "public-root":
				if err := os.Chmod(root, 0o755); err != nil {
					t.Fatal(err)
				}
			case "root-symlink":
				link := filepath.Join(base, "link")
				if err := os.Symlink(root, link); err != nil {
					t.Fatal(err)
				}
				root = link
			case "db-symlink":
				if err := os.Symlink(filepath.Join(base, "target"), filepath.Join(root, "catalog.sqlite")); err != nil {
					t.Fatal(err)
				}
			case "db-hardlink":
				target := filepath.Join(base, "target")
				if err := os.WriteFile(target, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(target, filepath.Join(root, "catalog.sqlite")); err != nil {
					t.Fatal(err)
				}
			case "sidecar-symlink", "lock-symlink":
				name := "catalog.sqlite-wal"
				if kind == "lock-symlink" {
					name = ".piclib.lock"
				}
				if err := os.Symlink(filepath.Join(base, "target"), filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			case "public-db":
				if err := os.WriteFile(filepath.Join(root, "catalog.sqlite"), nil, 0o644); err != nil {
					t.Fatal(err)
				}

			case "invalid-db":
				if err := os.WriteFile(filepath.Join(root, "catalog.sqlite"), []byte(strings.Repeat("not sqlite", 10)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if store, err := Open(ctx, root); err == nil {
				store.Close()
				t.Fatal("unsafe state directory/database accepted")
			}
		})
	}
}
