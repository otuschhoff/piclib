package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestQueuedEditorPrivacyRecheckedBeforeWorker(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(_ context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		calls.Add(1)
		sum := sha256.Sum256([]byte("fixture"))
		return source.Result{SHA256: hex.EncodeToString(sum[:]), Bytes: item.Signature.Size}, nil
	}}
	engine, store, root, path := fixture(t, handler)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	photo, err := store.CreatePhoto(ctx, "initially public")
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.AddVersion(ctx, photo.ID, photo.Revision, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := store.AddRepresentation(ctx, version.ID, version.Revision, catalog.Representation{Role: "original", Format: "jpeg", Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddFile(ctx, rep.ID, rep.Revision, catalog.FileInstance{RootID: root.ID, RelativePath: "one.jpg", Status: "present", SizeBytes: 7}); err != nil {
		t.Fatal(err)
	}
	editor, err := store.SavePrincipal(ctx, catalog.Principal{Username: "queuededitor", Role: "editor", Hash: strings.Repeat("a", 64)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor := catalog.WithAuthority(ctx, catalog.Authority{Principal: editor, Capability: catalog.EditLibrary, Action: "queued privacy test"})
	if err := os.WriteFile(filepath.Join(path, "two.jpg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ids := make([]catalog.ID, 0, 2)
	for _, name := range []string{"one.jpg", "two.jpg"} {
		sig, err := root.Source.Inspect(name)
		if err != nil {
			t.Fatal(err)
		}
		id, err := store.CreateJob(actor, catalog.Job{Key: "privacy-queued-" + name, Intent: name, Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: name, Signature: sig}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	photo, _ = store.Photo(ctx, photo.ID)
	if _, _, err := store.SetPhotoPrivacy(ctx, []catalog.PhotoPrivacyRevision{{ID: photo.ID, Revision: photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	resumed, err := New(ctx, store, engine.library, nil, handler)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if job := terminal(t, store, ids[0]); job.State != "failed" || job.Failed != 1 || job.Completed != 0 {
		t.Fatal("private queued work was performed", job)
	}
	if job := terminal(t, store, ids[1]); job.State != "completed" || job.Completed != 1 {
		t.Fatal("unrelated public work did not finish", job)
	}
	if calls.Load() != 1 {
		t.Fatal("private worker was invoked", calls.Load())
	}
}
