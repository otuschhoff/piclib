package apple

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/storage"
)

func TestCommittedWALIsInspectedWithoutTouchingSource(t *testing.T) {
	source := t.TempDir()
	main := filepath.Join(source, "catalog.sqlite")
	db, err := storage.Open(main)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		"PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE synthetic_committed(id INTEGER PRIMARY KEY)",
		"INSERT INTO synthetic_committed VALUES(1),(2)",
		"PRAGMA user_version=73",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO synthetic_committed VALUES(3)"); err != nil {
		t.Fatal(err)
	}
	before := sourceInventory(t, source)
	report, err := Inspect(context.Background(), source, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Catalogs) != 1 || !report.Catalogs[0].WALIncluded || report.Catalogs[0].UserVersion != 73 || len(report.Catalogs[0].Tables) != 1 {
		t.Fatalf("committed WAL schema was lost: %+v", report)
	}
	if err := compare(before, sourceInventory(t, source)); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	snapshot := filepath.Join(t.TempDir(), "private.sqlite")
	for _, e := range before {
		if e.name == "catalog.sqlite" {
			if err := copyVerified(context.Background(), root, e, snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if e.name == "catalog.sqlite-wal" {
			if err := copyVerified(context.Background(), root, e, snapshot+"-wal"); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyDB, err := openSnapshot(context.Background(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	queryErr := copyDB.QueryRow("SELECT count(*) FROM synthetic_committed").Scan(&count)
	if err := errors.Join(queryErr, copyDB.Close()); err != nil || count != 2 {
		t.Fatalf("private copy included uncommitted data or lost WAL: %d %v", count, err)
	}
	wal, err := os.ReadFile(main + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []struct {
		name string
		data []byte
	}{
		{"truncated-header", wal[:12]}, {"truncated-frame", wal[:len(wal)-1]},
		{"wrong-magic", append([]byte("bad!"), wal[4:]...)},
		{"frame-checksum", append(append([]byte{}, wal[:len(wal)-1]...), wal[len(wal)-1]^1)},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			corrupt := writeFixture(t, t.TempDir(), "catalog-wal", mutation.data)
			if err := validateWAL(context.Background(), main, corrupt); err == nil {
				t.Fatal("invalid WAL silently accepted")
			}
		})
	}
}

func TestRollbackJournalIsNotSilentlyIgnored(t *testing.T) {
	source := t.TempDir()
	main := fixtureCatalog(t, source, "catalog.sqlite")
	writeFixture(t, source, filepath.Base(main)+"-journal", []byte("possible hot rollback journal"))
	if _, err := Inspect(context.Background(), source, true); err == nil {
		t.Fatal("ignored rollback journal")
	}
}
