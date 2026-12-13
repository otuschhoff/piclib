package scanning

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestRootDisappearingDuringExtractionCannotApplyStagedAbsence(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	for _, name := range []string{"gone.jpg", "changed.jpg"} {
		photo(t, filepath.Join(path, name))
	}
	complete(t, s, root.ID, "midscan-offline-initial")
	old, err := store.ObservedPath(ctx, root.ID, "gone.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(path, "gone.jpg")); err != nil {
		t.Fatal(err)
	}
	photo(t, filepath.Join(path, "changed.jpg"))
	original := s.Extract
	offline := path + "-offline"
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		result, err := original(ctx, file)
		if err != nil {
			return result, err
		}
		if err := os.Rename(path, offline); err != nil {
			return catalog.Extraction{}, err
		}
		return result, nil
	}
	defer func() {
		if err := os.Rename(offline, path); err != nil {
			t.Error(err)
		}
	}()
	run := complete(t, s, root.ID, "midscan-offline-interrupted")
	if run.InventoryComplete || run.State != "failed" {
		t.Fatalf("unavailable extraction pass considered complete: %+v", run)
	}
	retained, err := store.ObservedFile(ctx, old.ID)
	if err != nil || retained.Status != "present" {
		t.Fatalf("disconnect marked absent file missing: %+v %v", retained, err)
	}
}
func TestExplicitNewIdentityOverridesOldTombstoneOnLaterScans(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "tombstone-override-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Photo(ctx, old.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePhoto(ctx, p.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	run := complete(t, s, root.ID, "tombstone-override-review")
	entries, err := store.Discoveries(ctx, run.JobID, "", "review")
	if err != nil || len(entries) != 1 {
		t.Fatalf("tombstone not reviewed: %+v %v", entries, err)
	}
	id, err := s.Resolve(ctx, entries[0].ID, "", entries[0].Revision, true)
	if err != nil || id == old.ID {
		t.Fatalf("explicit new identity: %s %v", id, err)
	}
	next := complete(t, s, root.ID, "tombstone-override-rescan")
	if next.Review != 0 || next.Unchanged != 1 {
		t.Fatalf("explicit identity overridden by historic tombstone: %+v", next)
	}
}
