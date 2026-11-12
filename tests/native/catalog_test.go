//go:build integration

package native_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"piclib/internal/catalog"
	"piclib/internal/testutil"
)

func TestRuntimeOpensDurableCatalogAcrossRestart(t *testing.T) {
	ctx := context.Background()
	process := testutil.StartRuntime(t, "--server")
	client := testutil.PairRuntime(t, process.Access(t))
	client.Probe(t)
	if _, err := os.Stat(filepath.Join(process.Library, "catalog.sqlite")); err != nil {
		t.Fatalf("actual runtime did not initialize catalog: %v", err)
	}
	if store, err := catalog.Open(ctx, process.Library); err == nil {
		store.Close()
		t.Fatal("runtime catalog did not hold library writer lock")
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	store, err := catalog.Open(ctx, process.Library)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := store.CreatePhoto(ctx, "repository fixture, not a production HTTP mutation")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := testutil.StartRuntime(t, "--server", "--library="+process.Library)
	restarted.Library = process.Library
	testutil.PairRuntime(t, restarted.Access(t)).Probe(t)
	restarted.Signal(t, os.Interrupt)
	restarted.Wait(t)
	store, err = catalog.Open(ctx, process.Library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	after, err := store.Info(ctx)
	if err != nil || after != info {
		t.Fatalf("runtime restart changed catalog identity: %+v %v", after, err)
	}
	retained, err := store.Photo(ctx, photo.ID)
	if err != nil || retained.Description != photo.Description || retained.ID != photo.ID {
		t.Fatalf("runtime restart lost durable photo: %+v %v", retained, err)
	}
}
