package drivesync

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/storage"
)

func TestDriveCatalogBackupSnapshotPruneAndPreviewIgnore(t *testing.T) {
	f := fixture(t, true)
	// Enable catalog DB backup on the selection.
	f.selection.BackupCatalog = true
	f.selection.OriginalMetadataConsent = true
	saved, err := f.service.SaveSelection(f.ctx, f.selection)
	if err != nil {
		t.Fatal(err)
	}
	f.selection = saved

	// Run 4 backups (with distinct names via small delay or pre-seeded older files)
	// so retention prunes beyond the latest 3.
	for _, oldName := range []string{
		".piclib-catalog-backup.20260101T000001Z.sqlite.gz",
		".piclib-catalog-backup.20260101T000002Z.sqlite.gz",
		".piclib-catalog-backup.20260101T000003Z.sqlite.gz",
	} {
		id, err := f.provider.GenerateID(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.provider.Upload(f.ctx, driveprovider.UploadRequest{ID: id, ParentID: f.selection.FolderID, Name: oldName, MIMEType: "application/gzip", Intent: uuid.NewString(), Content: []byte("old-backup")}); err != nil {
			t.Fatal(err)
		}
	}

	updated, err := f.service.BackupCatalog(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatalf("BackupCatalog failed: %v", err)
	}
	if updated.CatalogBackupAt == "" || updated.CatalogBackupBytes <= 0 {
		t.Fatalf("expected backup metadata recorded, got %+v", updated)
	}

	listed, err := f.provider.ListAll(f.ctx, f.selection.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	var liveBackups []string
	var latestID string
	for _, item := range listed {
		if !item.Trashed && isCatalogBackup(item.Name) {
			liveBackups = append(liveBackups, item.Name)
			if !strings.Contains(item.Name, "20260101") {
				latestID = item.ID
			}
		}
	}
	if len(liveBackups) != maxRetainedDBBackups {
		t.Fatalf("expected %d retained backups after pruning, got %d (%v)", maxRetainedDBBackups, len(liveBackups), liveBackups)
	}
	if latestID == "" {
		t.Fatalf("fresh backup not found in %v", liveBackups)
	}

	// Verify the uploaded gzipped payload decompresses into a valid SQLite DB
	// with ephemeral plan records scrubbed.
	fetched, err := f.provider.Get(f.ctx, latestID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := f.provider.Download(f.ctx, latestID, fetched.ETag, MaxFileBytes)
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("backup is not valid gzip: %v", err)
	}
	sqliteBytes, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatal(err)
	}
	restoredPath := filepath.Join(t.TempDir(), "restored.sqlite")
	if err := os.WriteFile(restoredPath, sqliteBytes, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(restoredPath)
	if err != nil {
		t.Fatalf("restored sqlite invalid: %v", err)
	}
	defer db.Close()
	var planCount int
	if err := db.QueryRowContext(f.ctx, "SELECT count(*) FROM drive_records WHERE kind='plan'").Scan(&planCount); err != nil {
		t.Fatal(err)
	}
	if planCount != 0 {
		t.Fatalf("expected ephemeral drive plans scrubbed from backup, got %d", planCount)
	}

	// Preview must cleanly ignore .piclib-catalog-backup.*.sqlite.gz files.
	plan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatalf("Preview failed with backup files present: %v", err)
	}
	for _, item := range plan.Items {
		if isCatalogBackup(filepath.Base(item.Path)) {
			t.Fatalf("backup file leaked into sync plan: %+v", item)
		}
	}
	_ = time.Second
}
