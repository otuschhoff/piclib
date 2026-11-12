package catalog

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestPhase13MigrationPreservesOperationJournal(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:9]); err != nil {
		t.Fatal(err)
	}
	const id = "c147c3f4-d3a6-42b3-8db4-7768261db648"
	if _, err := db.Exec("INSERT INTO operations(id,request_hash,mode,plan) VALUES(?,'legacy','copy','{}')", id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filename, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	op, err := store.Operation(ctx, id)
	if err != nil || op.Mode != "copy" || op.RequestHash != "legacy" {
		t.Fatal("prior journal changed", op, err)
	}
	var tables int
	if err := store.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name LIKE 'similarity_%' AND type='table'").Scan(&tables); err != nil || tables < 2 {
		t.Fatal("similarity schema missing", tables, err)
	}
	var version int
	if err := store.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != len(migrationNames) {
		t.Fatal(version, err)
	}
}
