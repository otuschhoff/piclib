package statistics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestLibraryAuxiliaryCurrentManagedArtifactsAndRevokedRoot(t *testing.T) {
	ctx := context.Background()
	library := filepath.Join(t.TempDir(), "library")
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	directory := t.TempDir()
	for name, size := range map[string]int{"image.jpg": 2, "image.jpg.xmp": 7, "image.xmp": 11, ".piclib-recovery/fixture/original.jpg": 13, ".piclib-recovery/fixture/undo.jpg": 17, "target.piclib.tmp": 19} {
		target := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := source.Authorize(directory, library)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := store.AuthorizeRoot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfigureRoot(ctx, grant.ID, grant.Revision, "managed", false); err != nil {
		t.Fatal(err)
	}
	grant, err = store.AuthorizedRoot(ctx, grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err != nil {
		t.Fatal(err)
	}
	photo, err := store.CreatePhoto(ctx, "Managed artifact fixture")
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.AddVersion(ctx, photo.ID, photo.Revision, 1, "Original")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := store.AddRepresentation(ctx, v.ID, v.Revision, catalog.Representation{Role: "original", Format: "jpeg", Width: 1, Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.Inspect("image.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddFile(ctx, rep.ID, rep.Revision, catalog.FileInstance{RootID: grant.ID, RelativePath: "image.jpg", Status: "present", SizeBytes: sig.Size, ModifiedNS: sig.Modified}); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte{0, 0})
	clock, err := store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateOperation(ctx, catalog.Operation{
		ID: uuid.NewString(), RequestHash: hex.EncodeToString(digest[:]), Mode: "copy",
		Plan: catalog.OperationPlan{Destination: grant, Files: []catalog.OperationFile{{
			SourceRoot: &grant.ID, SourceRevision: grant.Revision, Source: "image.jpg", Signature: sig, SHA256: hex.EncodeToString(digest[:]),
			Destination: "target.jpg", Temporary: "target.piclib.tmp", Recovery: ".piclib-recovery/fixture/original.jpg", UndoRecovery: ".piclib-recovery/fixture/undo.jpg",
		}}},
	}, clock)
	if err != nil {
		t.Fatal(err)
	}
	observe := LibraryAuxiliary(library, store)
	aux, err := observe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range aux {
		for id, size := range map[string]int64{"sidecars": 18, "recovery": 30, "staging": 19} {
			if a.ID == id && (a.Bytes != size || a.State != "observed") {
				t.Fatal(a)
			}
		}
	}
	if err := store.RebuildStatistics(ctx, false, aux); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.Statistics(ctx)
	if err != nil || snapshot.Categories[0].Bytes != 2 {
		t.Fatal("auxiliary inflated photo payload", snapshot.Categories, err)
	}
	if err := store.RevokeRoot(ctx, grant.ID, grant.Revision); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(directory, directory+"-disconnected"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(directory+"-disconnected", directory)
	aux, err = observe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range aux {
		if (a.ID == "sidecars" || a.ID == "recovery") && (a.Bytes != 0 || a.State != "observed") {
			t.Fatal("revoked root was probed or traversed", a)
		}
	}
}
