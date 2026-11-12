package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEmptyTableHighWaterSurvivesBackup(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	photo, err := store.CreatePhoto(ctx, "published then pruned by offline maintenance")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("DELETE FROM photos WHERE id=?", photo.ID); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "restored")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.Backup(ctx, filepath.Join(root, "catalog.sqlite")); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	next, err := restored.CreatePhoto(ctx, "must not reuse published ID")
	if err != nil || next.ID != "2" {
		t.Fatalf("backup/restore lost sequence when no rows remained: %+v %v", next, err)
	}
}

func TestOpenRejectsCorruptRelationshipsAndSettings(t *testing.T) {
	for _, damage := range []string{
		"PRAGMA foreign_keys=OFF; INSERT INTO photo_versions(photo_id,number,title) VALUES(999,1,'orphan')",
		"UPDATE library_info SET timezone='Local'",
		"UPDATE library_info SET uuid='aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaz'",
		"DELETE FROM library_info",
		"INSERT INTO schema_migrations(version,checksum) VALUES(99,'extra')",
	} {
		t.Run(damage, func(t *testing.T) {
			store, root := testStore(t)
			if _, err := store.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if next, err := Open(context.Background(), root); err == nil {
				next.Close()
				t.Fatal("corrupt relationships/library identity/ledger accepted")
			}
		})
	}
}
