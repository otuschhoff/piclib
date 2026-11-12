package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccessMigrationFromPhase05(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "library")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:2]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner, err := store.Owner(ctx)
	if err != nil || owner.Hash != "" || owner.Revision != 1 {
		t.Fatalf("owner: %+v %v", owner, err)
	}
	hash := strings.Repeat("x", 100)
	if err := store.SetOwnerHash(ctx, 1, hash); err != nil {
		t.Fatal(err)
	}
	if err := store.SetOwnerHash(ctx, 1, hash); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale credential update: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	owner, err = reopened.Owner(ctx)
	if err != nil || owner.Hash != hash || owner.Revision != 2 {
		t.Fatalf("persisted owner: %+v %v", owner, err)
	}
	var triggers int
	if err := reopened.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type='trigger' AND name LIKE 'clock_%'").Scan(&triggers); err != nil || triggers != 21 {
		t.Fatalf("checksummed clock triggers: %d %v", triggers, err)
	}
}

func TestRevisionedPhotoPages(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	empty, err := store.ListPhotos(ctx, "", 2, 0)
	if err != nil || empty.Photos == nil || len(empty.Photos) != 0 || empty.More {
		t.Fatalf("empty page: %+v %v", empty, err)
	}
	photo, _, _, _, _ := testGraph(t, store)
	second, err := store.CreatePhoto(ctx, "Second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePhoto(ctx, "Third"); err != nil {
		t.Fatal(err)
	}
	first, err := store.ListPhotos(ctx, "", 1, 0)
	if err != nil || !first.More || len(first.Photos) != 1 || first.Photos[0].ID != photo.ID {
		t.Fatalf("first: %+v %v", first, err)
	}
	page, err := store.ListPhotos(ctx, photo.ID, 2, first.Revision)
	if err != nil || page.More || len(page.Photos) != 2 || page.Photos[0].ID != second.ID {
		t.Fatalf("seek: %+v %v", page, err)
	}
	for _, table := range []string{"photos", "photo_versions", "representations", "file_instances", "roots", "library_info"} {
		before, err := store.ListPhotos(ctx, "", 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.Exec("UPDATE " + table + " SET rowid=rowid"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ListPhotos(ctx, "", 1, before.Revision); !errors.Is(err, ErrStaleCursor) {
			t.Fatalf("%s failed to invalidate: %v", table, err)
		}
	}
	for _, limit := range []int{-1, 0, 201} {
		if _, err := store.ListPhotos(ctx, "", limit, 0); err == nil {
			t.Fatalf("accepted limit %d", limit)
		}
	}
}
