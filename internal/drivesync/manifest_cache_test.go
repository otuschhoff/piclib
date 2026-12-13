package drivesync

import (
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func TestManifestCacheRevalidatesGetEvenWhenListSnapshotIsStale(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	files, err := f.provider.ListAll(f.ctx, "folder")
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.store.Info(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	cache := map[string]*manifestNode{}
	log, err := readManifestLog(f.ctx, f.provider, files, info.UUID, f.selection.ID, cache)
	if err != nil {
		t.Fatal(err)
	}
	id := log.tip.file.ID
	current := f.provider.files[id]
	current.Version++
	current.ETag = `"tampered-after-list"`
	f.provider.files[id] = current
	f.provider.data[id] = []byte("not a manifest")
	// Deliberately replay the old complete list; current Get must defeat it.
	if _, err := readManifestLog(f.ctx, f.provider, files, info.UUID, f.selection.ID, cache); err == nil {
		t.Fatal("stale list allowed a cached manifest to hide current tampering")
	}
}

func TestManifestSettlementNeverChangesReviewedPayloadComparison(t *testing.T) {
	before := driveprovider.File{ID: "one", Version: 1, HeadRevisionID: "head", ETag: `"reviewed"`, Name: "payload.jpg"}
	after := before
	after.Version++
	after.ETag = `"different"`
	if sameRemote(before, after) {
		t.Fatal("manifest proof changes relaxed a reviewed payload snapshot")
	}
}
