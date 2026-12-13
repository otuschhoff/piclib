package preservation

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestBackupRestorePreservesTagIdentityAliasesScopedAuthorityAndRecovery(t *testing.T) {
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
	photo, err := store.CreatePhoto(ctx, "private synthetic backup")
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{"backup original", "unrelated preserved"}
	if err := store.EditMetadata(ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Tags: &labels}); err != nil {
		t.Fatal(err)
	}
	page, err := store.Tags(ctx, "backup original", "", 100, false)
	if err != nil || len(page.Tags) != 1 {
		t.Fatal(page, err)
	}
	tag := page.Tags[0]
	rename, err := store.ManageTag(ctx, tag.ID, tag.Revision, "rename", "Backup renamed", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.ManageTag(ctx, tag.ID, rename.Tag.Revision, "delete", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCounters(ctx, catalog.HighWater{Tags: 900, TagHistory: 800}); err != nil {
		t.Fatal(err)
	}
	service := Service{Store: store, Library: library, WithStateLock: func(_ context.Context, fn func() error) error { return fn() }}
	backup, err := service.Backup(ctx, BackupOptions{Consent: true})
	if err != nil {
		t.Fatal(err)
	}
	input, err := service.OpenBackup(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "restored")
	_, restoreErr := RestoreBackup(ctx, input, destination, RestoreOptions{Library: info.UUID})
	if err := errors.Join(restoreErr, input.Close()); err != nil {
		t.Fatal(err)
	}
	restored, err := catalog.Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	copy, err := restored.Tag(ctx, tag.ID)
	if err != nil || !copy.Deleted || copy.Revision != deleted.Tag.Revision {
		t.Fatal("backup tag identity/revision changed", copy, err)
	}
	page, err = restored.Tags(ctx, "backup original", "", 100, true)
	if err != nil || len(page.Tags) != 1 || page.Tags[0].ID != tag.ID {
		t.Fatal("backup lost historical alias", page, err)
	}
	recovery, err := restored.RestoreTagHistory(ctx, tag.ID, deleted.HistoryID, copy.Revision)
	if err != nil || recovery.Tag.Deleted || recovery.Tag.Assigned != 1 {
		t.Fatal("backup recovery journal not usable", recovery, err)
	}
	selection, err := restored.TagSelection(ctx, []catalog.ID{photo.ID}, "", 100)
	if err != nil || len(selection.Tags) != 2 {
		t.Fatal("backup recovery lost unrelated assignments", selection, err)
	}
	next, err := restored.CreateTag(ctx, "after restored backup")
	if err != nil {
		t.Fatal(err)
	}
	number, err := next.ID.Int64()
	if err != nil || number != 901 {
		t.Fatal("backup tag counter recycled", number, err)
	}
	history, err := restored.TagHistory(ctx, tag.ID, "", 100)
	if err != nil || len(history.History) < 3 {
		t.Fatal("backup lost tag journal", history, err)
	}
	number, err = recovery.HistoryID.Int64()
	if err != nil || number != 801 {
		t.Fatal("backup journal counter recycled", number, err)
	}
}
