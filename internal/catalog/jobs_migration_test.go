package catalog

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestJobsMigrationFromPhase06PreservesCatalogAndOwner(t *testing.T) {
	ctx := context.Background()
	library := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(library, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(library, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:3]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO photos(id,description) VALUES(37,'retained phase06 photo'); UPDATE owner_credentials SET password_hash='opaque fixture hash',revision=4"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner, err := store.Owner(ctx)
	if err != nil || owner.Revision != 4 || owner.Hash != "opaque fixture hash" {
		t.Fatalf("owner lost: %+v %v", owner, err)
	}
	id, err := EncodeID(37)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := store.Photo(ctx, id)
	if err != nil || photo.Description != "retained phase06 photo" {
		t.Fatalf("photo lost: %+v %v", photo, err)
	}
	jobs, err := store.Jobs(ctx, "", 50)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("unexpected migrated work: %+v %v", jobs, err)
	}
	info, err := store.Info(ctx)
	if err != nil || info.SchemaVersion != len(migrationNames) {
		t.Fatalf("schema: %+v %v", info, err)
	}
}
