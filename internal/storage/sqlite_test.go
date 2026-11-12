package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSQLiteCapabilitiesAndLiveBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "3000", "synchronous": "2", "fullfsync": "1"} {
		var got string
		if err := db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %s != %s: %v", pragma, got, want, err)
		}
	}
	for _, statement := range []string{
		"CREATE TABLE photos(id INTEGER PRIMARY KEY)",
		"CREATE TABLE versions(id INTEGER PRIMARY KEY, photo INTEGER REFERENCES photos(id))",
		"INSERT INTO photos VALUES(1)",
		"CREATE VIRTUAL TABLE comments USING fts5(body)",
		"INSERT INTO comments VALUES('Olympus beach photograph')",
		"PRAGMA wal_autocheckpoint=0",
		"INSERT INTO comments VALUES('uncheckpointed live backup evidence')",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO versions VALUES(1,999)"); err == nil {
		t.Fatal("foreign keys are not enforced")
	}
	var found string
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() <= 32 {
		t.Fatalf("test must exercise real uncheckpointed WAL pages: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT body FROM comments WHERE comments MATCH ?", "Olympus").Scan(&found); err != nil || found != "Olympus beach photograph" {
		t.Fatalf("FTS5 failed: %s, %v", found, err)
	}
	writer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO comments VALUES('uncommitted writer transaction')"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "online snapshot.sqlite")
	if err := Backup(ctx, db, backup); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("source writer could not commit after online backup: %v", err)
	}
	restored, err := Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.QueryRowContext(ctx, "SELECT body FROM comments WHERE comments MATCH 'uncheckpointed'").Scan(&found); err != nil {
		t.Fatalf("backup lost committed WAL data: %v", err)
	}
	var count int
	if err := restored.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE comments MATCH 'uncommitted'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("backup included an uncommitted concurrent write: %d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE comments MATCH 'uncommitted'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("source writer's later commit was lost: %d, %v", count, err)
	}
	var integrity string
	if err := restored.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("backup integrity: %s, %v", integrity, err)
	}
	if err := Backup(ctx, db, backup); err == nil {
		t.Fatal("backup silently overwrote an existing destination")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	failed := filepath.Join(t.TempDir(), "cancelled.sqlite")
	if err := Backup(cancelled, db, failed); err == nil {
		t.Fatal("cancelled backup succeeded")
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatalf("failed backup left a success-shaped file: %v", err)
	}
}
