package preservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestBackupRestorePreservesIdentityAndCounters(t *testing.T) {
	ctx := context.Background()
	library := filepath.Join(t.TempDir(), "source")
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := store.CreatePhoto(ctx, "Private caption")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCounters(ctx, catalog.HighWater{Photos: 900, Versions: 800, Representations: 700, FileInstances: 600}); err != nil {
		t.Fatal(err)
	}
	service := Service{Store: store, Library: library, WithStateLock: func(_ context.Context, fn func() error) error { return fn() }}
	if _, err := service.Backup(ctx, BackupOptions{}); !errors.Is(err, catalog.ErrInvariant) {
		t.Fatal("backup missing explicit consent", err)
	}
	backup, err := service.Backup(ctx, BackupOptions{Consent: true})
	if err != nil {
		t.Fatal(err)
	}
	file, err := service.OpenBackup(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "restored")
	manifest, err := RestoreBackup(ctx, file, destination, RestoreOptions{Library: info.UUID, HighWater: catalog.HighWater{Photos: 1000}})
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if manifest.Library != info.UUID || manifest.HighWater.Photos != 900 {
		t.Fatalf("identity/counters: %+v", manifest)
	}
	restored, err := catalog.Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	got, err := restored.Photo(ctx, photo.ID)
	if err != nil || got.Description != photo.Description {
		t.Fatal("lost photo", err)
	}
	next, err := restored.CreatePhoto(ctx, "After restore")
	if err != nil || next.ID != "z9" {
		t.Fatalf("counter reconciliation: %s %v", next.ID, err)
	}
	original, err := store.CreatePhoto(ctx, "Source unchanged")
	if err != nil || original.ID != "w5" {
		t.Fatalf("snapshot changed source counter: %s %v", original.ID, err)
	}
	input, err := service.OpenBackup(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if _, err := RestoreBackup(ctx, input, destination, RestoreOptions{}); err == nil {
		t.Fatal("overwrote existing restored library")
	}
	if _, err := os.Stat(filepath.Join(destination, "browser-access.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("restored browser token")
	}
}
