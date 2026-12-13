package scanning

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestCopyMoveHashReconciliationAndAmbiguity(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "copy-move-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(path, "one.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "copy.jpg"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(path, "one.jpg")); err != nil {
		t.Fatal(err)
	}
	run := complete(t, s, root.ID, "unique-hash-move")
	moved, err := store.ObservedPath(ctx, root.ID, "copy.jpg")
	if err != nil || moved.ID != old.ID || run.Review != 0 {
		t.Fatalf("unique hash reconnection: %+v %+v %v", run, moved, err)
	}
	if err := os.Remove(filepath.Join(path, "copy.jpg")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.jpg", "b.jpg"} {
		if err := os.WriteFile(filepath.Join(path, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ambiguous := complete(t, s, root.ID, "ambiguous-hash-copies")
	if ambiguous.Review != 2 || ambiguous.Cataloged != 0 {
		t.Fatalf("ambiguous copies stole identity: %+v", ambiguous)
	}
	retained, err := store.ObservedFile(ctx, old.ID)
	if err != nil || retained.Status != "missing" {
		t.Fatalf("old missing identity: %+v %v", retained, err)
	}
}
func TestRenameCyclePreservesEveryIdentity(t *testing.T) {
	for _, mode := range []string{"stable", "legacy", "mixed-legacy", "stable-renumbered"} {
		t.Run(mode, func(t *testing.T) {
			s, store, _, root, path := setup(t)
			ctx := context.Background()
			for _, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
				photo(t, filepath.Join(path, name))
			}
			complete(t, s, root.ID, "cycle-initial")
			if mode != "stable" {
				db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(path), "state", "catalog.sqlite")+"?_pragma=busy_timeout(5000)")
				if err != nil {
					t.Fatal(err)
				}
				query := "UPDATE file_observations SET signature=json_remove(signature,'$.VolumeUUID')"
				if mode == "mixed-legacy" {
					query += " WHERE file_id%2=0"
				}
				if mode == "stable-renumbered" {
					query = "UPDATE file_observations SET device=CAST(device AS INTEGER)+1,signature=json_set(signature,'$.Identity.Device',json_extract(signature,'$.Identity.Device')+1)"
				}
				_, err = db.ExecContext(ctx, query)
				closeErr := db.Close()
				if err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
			a, err := store.ObservedPath(ctx, root.ID, "a.jpg")
			if err != nil {
				t.Fatal(err)
			}
			b, err := store.ObservedPath(ctx, root.ID, "b.jpg")
			if err != nil {
				t.Fatal(err)
			}
			c, err := store.ObservedPath(ctx, root.ID, "c.jpg")
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range [][2]string{{"a.jpg", "tmp"}, {"b.jpg", "a.jpg"}, {"c.jpg", "b.jpg"}, {"tmp", "c.jpg"}} {
				if err := os.Rename(filepath.Join(path, pair[0]), filepath.Join(path, pair[1])); err != nil {
					t.Fatal(err)
				}
			}
			run := complete(t, s, root.ID, "cycle-renamed")
			if run.Review != 0 || run.Cataloged != 3 {
				t.Fatalf("cycle did not reconcile: %+v", run)
			}
			for name, id := range map[string]catalog.ID{"a.jpg": b.ID, "b.jpg": c.ID, "c.jpg": a.ID} {
				got, err := store.ObservedPath(ctx, root.ID, name)
				if err != nil || got.ID != id {
					t.Fatalf("%s identity: %+v %v", name, got, err)
				}
			}
		})
	}
}
func TestUnavailableRootNeverMarksFilesMissing(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "offline-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-offline"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, root.ID, "offline-rejected", false); err == nil {
		t.Fatal("unavailable root scanned")
	}
	retained, err := store.ObservedFile(ctx, old.ID)
	if err != nil || retained.Status != "present" {
		t.Fatalf("offline triggered missing cleanup: %+v %v", retained, err)
	}
}
func TestThumbnailCacheDeduplicatesAndSurvivesUnavailableRoot(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "thumbnail-initial")
	file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}

	var renders atomic.Int32
	s.Render = func(context.Context, *os.File) ([]byte, string, error) {
		renders.Add(1)
		return []byte("controlled thumbnail bytes"), `{"method":"test"}`, nil
	}
	key := SourceRevision(file)
	for range 2 {
		thumb, err := s.Thumbnail(ctx, file.ID, key)
		if err != nil || len(thumb.JPEG) == 0 {
			t.Fatalf("thumbnail: %+v %v", thumb, err)
		}
	}
	if renders.Load() != 1 {
		t.Fatal("cache did not reuse recipe/source revision")
	}
	if _, err := s.Thumbnail(ctx, file.ID, "stale"); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if err := os.Rename(path, path+"-offline"); err != nil {
		t.Fatal(err)
	}
	thumb, err := s.Thumbnail(ctx, file.ID, key)
	if err != nil || !thumb.Offline || renders.Load() != 1 {
		t.Fatalf("offline cached preview: %+v %v", thumb, err)
	}
}
