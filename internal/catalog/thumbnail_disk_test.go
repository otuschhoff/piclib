package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
	"github.com/otuschhoff/piclib/internal/storage"
)

func thumbnailFilename(t *testing.T, library, key, kind string) string {
	t.Helper()
	name, err := thumbnailPath(key, kind)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(library, "cache", filepath.FromSlash(name))
}

func TestDiskThumbnailPayloadsExcludedFromCatalogAndBackups(t *testing.T) {
	s, library := testStore(t)
	ctx := t.Context()
	p, _, _, _, file := testGraph(t, s)
	observed := thumbnailObservation(t, s, file)
	revision := ThumbnailSourceRevision(observed)
	payload := bytes.Repeat([]byte("disposable JPEG payload "), (2<<20)/24)
	var before, after int64
	if err := s.db.QueryRowContext(ctx, "SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
		key := ThumbnailCacheKey(file.ID, revision, kind)
		if err := s.CacheFileThumbnail(ctx, observed, revision, kind, key, payload, `{}`); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(thumbnailFilename(t, library, key, kind))
		if err != nil || info.Size() != int64(len(payload)) || info.Mode().Perm() != 0600 {
			t.Fatal("payload is not a private disk file", info, err)
		}
	}
	if err := s.db.QueryRowContext(ctx, "SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if growth := after - before; growth > 256<<10 {
		t.Fatal("JPEG payloads enlarged the catalog instead of the disk cache", growth)
	}
	for _, tc := range []struct {
		name string
		save func(context.Context, string) error
	}{
		{"backup", s.Backup},
		{"snapshot", func(ctx context.Context, name string) error { return s.Snapshot(ctx, name, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "catalog.sqlite")
			if err := tc.save(ctx, target); err != nil {
				t.Fatal(err)
			}
			if err := PrepareSnapshotDatabase(ctx, target, false); err != nil {
				t.Fatal(err)
			}
			db, err := storage.Open(target)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, table := range []string{"thumbnail_cache", "thumbnail_cache_files", "thumbnail_cache_legacy", "thumbnail_cache_deletions"} {
				var count int
				if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
					t.Fatal("backup retained disposable cache state", table, count, err)
				}
			}
			var description string
			if err := db.QueryRowContext(ctx, "SELECT description FROM photos WHERE id=?", p.ID).Scan(&description); err != nil || description != p.Description {
				t.Fatal("cache exclusion damaged catalog data", description, err)
			}
		})
	}
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE file_instances SET status='offline' WHERE id=?", file.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
		data, _, err := reopened.CachedFileThumbnail(ctx, observed, revision, kind, ThumbnailCacheKey(file.ID, revision, kind))
		if err != nil || !bytes.Equal(data, payload) {
			t.Fatal("offline derivative lost after reopening", kind, err)
		}
	}
}

func legacyDiskThumbnailFixture(t *testing.T, owned bool) (string, ObservedFile, []byte) {
	t.Helper()
	library := filepath.Join(t.TempDir(), "library")
	if err := os.Mkdir(library, 0700); err != nil {
		t.Fatal(err)
	}
	reserved, err := os.OpenFile(filepath.Join(library, "catalog.sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(t.Context(), db, migrationNames[:29]); err != nil {
		t.Fatal(err)
	}
	file := ObservedFile{
		FileInstance: FileInstance{ID: "10", RepresentationID: "1", RootID: "1", RelativePath: "offline.jpg", Status: "offline", SizeBytes: 1234, Revision: 1},
		PhotoID:      "1", Signature: source.Signature{Size: 1234}, SHA256: fmt.Sprintf("%064x", 1), Pipeline: ScanPipeline,
	}
	signature, err := json.Marshal(file.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/not-mounted/thumbnail-migration','reference',1,'NFC');
		INSERT INTO photos(id,description) VALUES(1,'Offline photo');
		INSERT INTO photo_versions(id,photo_id,number,title) VALUES(1,1,1,'Original');
		INSERT INTO representations(id,version_id,role,format,width,height) VALUES(1,1,'original','jpeg',10,10);
		INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
			VALUES(32,1,1,'offline.jpg','offline.jpg','offline',1234,0);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO file_observations VALUES(?,'1','1','0',?,?,?,'{}')`,
		file.ID, string(signature), file.SHA256, ScanPipeline); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("legacy JPEG "), 8192)
	revision := ThumbnailSourceRevision(file)
	for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
		key := ThumbnailCacheKey(file.ID, revision, kind)
		if _, err := db.ExecContext(t.Context(), "INSERT INTO thumbnail_cache VALUES(?,?,?,1)", key, payload, `{}`); err != nil {
			t.Fatal(err)
		}
		if owned {
			if _, err := db.ExecContext(t.Context(), "INSERT INTO thumbnail_cache_files VALUES(?,?,?,?)", key, file.ID, revision, kind); err != nil {
				t.Fatal(err)
			}
		}
	}
	return library, file, payload
}

func TestDiskThumbnailMigrationResumesWithoutLosingLegacyPayloads(t *testing.T) {
	for _, tc := range []struct {
		name  string
		owned bool
	}{{"unowned legacy cache", false}, {"schema 29 owned cache", true}} {
		t.Run(tc.name, func(t *testing.T) {
			library, file, payload := legacyDiskThumbnailFixture(t, tc.owned)
			if err := os.Mkdir(filepath.Join(library, "cache"), 0700); err != nil {
				t.Fatal(err)
			}
			obstruction := filepath.Join(library, "cache", "previews")
			if err := os.WriteFile(obstruction, []byte("controlled migration interruption"), 0600); err != nil {
				t.Fatal(err)
			}
			if store, err := Open(t.Context(), library); err == nil {
				store.Close()
				t.Fatal("disk migration ignored unwritable preview directory")
			} else if !strings.Contains(err.Error(), "thumbnail disk migration") {
				t.Fatal("fixture failed before exercising payload migration", err)
			}
			db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			var retained int
			if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM thumbnail_cache_legacy").Scan(&retained); err != nil || retained < 1 {
				t.Fatal("failed migration destroyed unmoved JPEGs", retained, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(obstruction); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				store, err := Open(t.Context(), library)
				if err != nil {
					t.Fatal("interrupted disk migration did not resume", err)
				}
				t.Cleanup(func() { store.Close() })
				revision := ThumbnailSourceRevision(file)
				for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
					key := ThumbnailCacheKey(file.ID, revision, kind)
					data, _, err := store.CachedFileThumbnail(t.Context(), file, revision, kind, key)
					if err != nil || !bytes.Equal(data, payload) {
						t.Fatal("migrated offline JPEG lost", kind, err)
					}
					var owner ID
					if err := store.db.QueryRowContext(t.Context(), "SELECT file_id FROM thumbnail_cache_files WHERE cache_key=?", key).Scan(&owner); err != nil || owner != file.ID {
						t.Fatal("migration changed typed owner ID", owner, err)
					}
				}
				if err := store.db.QueryRowContext(t.Context(), "SELECT count(*) FROM thumbnail_cache_legacy").Scan(&retained); err != nil || retained != 0 {
					t.Fatal("migrated BLOBs remain in catalog", retained, err)
				}
				backup := filepath.Join(t.TempDir(), "catalog.sqlite")
				if err := store.Backup(t.Context(), backup); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(backup)
				if err != nil || bytes.Contains(data, payload[:1024]) {
					t.Fatal("backup retained legacy JPEG bytes in freed pages", err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDiskThumbnailMissingAndCorruptPayloadsRegenerate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(string) error
	}{
		{"deleted", os.Remove},
		{"truncated", func(name string) error { return os.WriteFile(name, []byte("short"), 0600) }},
		{"wrong checksum", func(name string) error { return os.WriteFile(name, []byte("damaged JPEG"), 0600) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, library := testStore(t)
			_, _, _, _, file := testGraph(t, s)
			observed := thumbnailObservation(t, s, file)
			revision := ThumbnailSourceRevision(observed)
			key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
			put := func() {
				t.Helper()
				if err := s.CacheFileThumbnail(t.Context(), observed, revision, ThumbnailDerivative, key, []byte("correct JPEG"), `{}`); err != nil {
					t.Fatal(err)
				}
			}
			put()
			if err := tc.damage(thumbnailFilename(t, library, key, ThumbnailDerivative)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.CachedFileThumbnail(t.Context(), observed, revision, ThumbnailDerivative, key); !errors.Is(err, ErrNotFound) {
				t.Fatal("damaged cache is not a regenerable miss", err)
			}
			var retained int
			if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM thumbnail_cache").Scan(&retained); err != nil || retained != 0 {
				t.Fatal("broken payload retained metadata", retained, err)
			}
			put()
			if data, _, err := s.CachedFileThumbnail(t.Context(), observed, revision, ThumbnailDerivative, key); err != nil || string(data) != "correct JPEG" {
				t.Fatal("cache did not recover", string(data), err)
			}
		})
	}
}

func TestDiskThumbnailRestartCleansInterruptedFilesAndDurableDeletions(t *testing.T) {
	s, library := testStore(t)
	ctx := t.Context()
	_, _, _, _, file := testGraph(t, s)
	observed := thumbnailObservation(t, s, file)
	revision := ThumbnailSourceRevision(observed)
	key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
	preview := ThumbnailCacheKey(file.ID, revision, PreviewDerivative)
	for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
		if err := s.CacheFileThumbnail(ctx, observed, revision, kind, ThumbnailCacheKey(file.ID, revision, kind), []byte("cached JPEG"), `{}`); err != nil {
			t.Fatal(err)
		}
	}
	orphan := fmt.Sprintf("%064x", 999)
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := s.writeThumbnailFile(ctx, orphan, ThumbnailDerivative, []byte("uncommitted JPEG")); err != nil {
			t.Fatal(err)
		}
		return ErrConflict
	}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	temp := filepath.Join(filepath.Dir(thumbnailFilename(t, library, key, ThumbnailDerivative)), ".tmp-interrupted")
	if err := os.WriteFile(temp, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	otherCache := filepath.Join(library, "cache", "model.bin")
	if err := os.WriteFile(otherCache, []byte("unrelated application cache"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM thumbnail_cache WHERE cache_key=?", preview); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO thumbnail_cache_deletions VALUES(?,?)", key, ThumbnailDerivative); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, name := range []string{temp, thumbnailFilename(t, library, orphan, ThumbnailDerivative), thumbnailFilename(t, library, preview, PreviewDerivative)} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("interrupted cache file survived restart", name, err)
		}
	}
	if data, _, err := reopened.CachedThumbnail(ctx, key); err != nil || string(data) != "cached JPEG" {
		t.Fatal("stale deletion queue erased a retained thumbnail", err)
	}
	if data, err := os.ReadFile(otherCache); err != nil || string(data) != "unrelated application cache" {
		t.Fatal("thumbnail cleanup touched another cache", err)
	}
}

func TestDiskThumbnailCleanupRetriesAndDrainsMultipleBatches(t *testing.T) {
	s, library := testStore(t)
	ctx := t.Context()
	_, _, _, _, file := testGraph(t, s)
	observed := thumbnailObservation(t, s, file)
	revision := ThumbnailSourceRevision(observed)
	key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
	if err := s.CacheFileThumbnail(ctx, observed, revision, ThumbnailDerivative, key, []byte("cached JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	name := thumbnailFilename(t, library, key, ThumbnailDerivative)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	obstruction := filepath.Join(name, "controlled-obstruction")
	if err := os.WriteFile(obstruction, []byte("prevent unlink"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFileThumbnails(ctx, file.ID, revision); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache_deletions").Scan(&pending); err != nil || pending != 1 {
		t.Fatal("failed disk unlink lost durable retry", pending, err)
	}
	if err := os.Remove(obstruction); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for i := range 300 {
			if _, err := tx.ExecContext(ctx, "INSERT INTO thumbnail_cache_deletions VALUES(?,?)", fmt.Sprintf("%064x", i+1), ThumbnailDerivative); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache_deletions").Scan(&pending); err != nil || pending != 0 {
		t.Fatal("deletion queue stopped after its first batch", pending, err)
	}
}

func TestDiskThumbnailRejectsSymlinkStorage(t *testing.T) {
	t.Run("cache directory", func(t *testing.T) {
		library := filepath.Join(t.TempDir(), "library")
		if err := os.Mkdir(library, 0700); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(library, "cache")); err != nil {
			t.Fatal(err)
		}
		if store, err := Open(t.Context(), library); err == nil {
			store.Close()
			t.Fatal("adopted symlink cache root")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatal("cache escaped the private library", entries, err)
		}
	})
	t.Run("payload", func(t *testing.T) {
		s, library := testStore(t)
		key := fmt.Sprintf("%064x", 1)
		if err := s.CacheThumbnail(t.Context(), key, []byte("cached JPEG"), `{}`); err != nil {
			t.Fatal(err)
		}
		name := thumbnailFilename(t, library, key, ThumbnailDerivative)
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "outside.jpg")
		if err := os.WriteFile(outside, []byte("cached JPEG"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, name); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.CachedThumbnail(t.Context(), key); !errors.Is(err, ErrInvariant) {
			t.Fatal("served symlink cache payload", err)
		}
	})
}
