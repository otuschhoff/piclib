package scanning

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoveryDoesNotReassignMissingIdenticalFilesFromOtherRoots(t *testing.T) {
	s, store, engine, root, path := setup(t)
	ctx := context.Background()
	original := filepath.Join(path, "one.jpg")
	photo(t, original)
	complete(t, s, root.ID, "independent-original")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	otherPath := filepath.Join(t.TempDir(), "other-discovery")
	if err := os.Mkdir(otherPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherPath, "copy.jpg"), data, 0600); err != nil {
		t.Fatal(err)
	}
	other, err := engine.Authorize(ctx, otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "independent-missing")
	run := complete(t, s, other.ID, "independent-discovery")
	discovered, err := store.ObservedPath(ctx, other.ID, "copy.jpg")
	if err != nil || run.Review != 0 || run.Cataloged != 1 || discovered.PhotoID == old.PhotoID || discovered.ID == old.ID {
		t.Fatal("cross-root bytes stole or blocked discovery", discovered, run, err)
	}
	retained, err := store.ObservedFile(ctx, old.ID)
	if err != nil || retained.Status != "missing" || retained.RootID != root.ID {
		t.Fatal("missing original was reassigned", retained, err)
	}
}
