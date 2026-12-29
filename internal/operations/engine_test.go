package operations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func operationFixture(t *testing.T, mode string) (*Engine, catalog.Operation, string) {
	return operationFixtureAt(t, mode, "", 0)
}

func operationFixtureAt(t *testing.T, mode, destination string, size int64) (*Engine, catalog.Operation, string) {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	library := filepath.Join(base, "state")
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	roots := []catalog.AuthorizedRoot{}
	for _, name := range []string{"source", "destination"} {
		p := filepath.Join(base, name)
		if name == "destination" && destination != "" {
			p = destination
		} else {
			if err := os.Mkdir(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		root, err := source.Authorize(p, library)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := store.AuthorizeRoot(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		grant = managedTestRoot(t, store, grant)
		if err := store.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, grant)
	}
	original := filepath.Join(roots[0].Source.Path, "original.jpg")
	if err := os.WriteFile(original, []byte("synthetic verified photo payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if size > 0 {
		if err := os.Truncate(original, size); err != nil {
			t.Fatal(err)
		}
	}
	sig, err := roots[0].Source.Inspect("original.jpg")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := (&source.Verifier{}).Verify(ctx, roots[0].Source, "original.jpg", sig, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := store.ReserveImport(ctx, roots[1].ID, "Synthetic", catalog.Extraction{Format: "jpeg", Width: 20, Height: 10, Metadata: json.RawMessage(`{"tags":{}}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	f.SourceRoot = &roots[0].ID
	f.SourceRevision = roots[0].Revision
	f.Source = "original.jpg"
	f.Signature = sig
	f.SHA256 = sum.SHA256
	f.Destination = "Photos/photo.jpg"
	f.Temporary = catalog.OperationTemporary(f.Destination, id, 1)
	f.Recovery = ".piclib-recovery/" + id + "/source.jpg"
	f.UndoRecovery = ".piclib-recovery/" + id + "/undo.jpg"
	plan := catalog.OperationPlan{Destination: roots[1], Files: []catalog.OperationFile{f}}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	revision, err := store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op, err := store.CreateOperation(ctx, catalog.Operation{ID: id, RequestHash: hex.EncodeToString(digest[:]), Mode: mode, Plan: plan}, revision)
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{Store: store, Library: library}, op, original
}
func TestPublicationJournalResumesEveryBoundary(t *testing.T) {
	for _, mode := range []string{"copy", "move"} {
		stages := []string{"before_copy", "temporary", "verified", "published", "before_catalog", "cataloged"}
		if mode == "move" {
			stages = append(stages, "before_retire", "source_renamed", "retired")
		}

		for _, stage := range stages {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				e, op, original := operationFixture(t, mode)
				ctx := context.Background()
				injected := errors.New("injected boundary interruption")
				e.Fault = func(point string, _ int) error {
					if point == stage {
						return injected
					}
					return nil
				}
				if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); !errors.Is(err, injected) {
					t.Fatal("fault did not stop operation", err)
				}
				if err := e.Store.Close(); err != nil {
					t.Fatal(err)
				}
				reopened, err := catalog.Open(ctx, e.Library)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				e.Store = reopened
				e.Fault = nil
				if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
					t.Fatal("restart recovery", err)
				}
				current, err := e.Store.Operation(ctx, op.ID)
				if err != nil || current.State != "completed" {
					t.Fatal(current.State, err)
				}
				entry := current.Plan.Files[0]
				file, err := e.Store.ObservedFile(ctx, *entry.File)
				if err != nil || file.SHA256 != entry.SHA256 || file.RelativePath != entry.Destination {
					t.Fatal("catalog checkpoint lost", file, err)
				}
				verified, err := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, entry.Destination, file.Signature, nil)
				if err != nil || verified.SHA256 != entry.SHA256 {
					t.Fatal("destination differs", err)
				}
				if mode == "copy" {
					if bytes, err := os.ReadFile(original); err != nil || string(bytes) != "synthetic verified photo payload" {
						t.Fatal("copy touched source", err)
					}
				} else {
					if _, err := os.Stat(original); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("move source not retired", err)
					}
					root, err := e.Store.AuthorizedRoot(ctx, *entry.SourceRoot)
					if err != nil {
						t.Fatal(err)
					}
					signature, err := root.Source.Inspect(entry.Recovery)
					if err != nil {
						t.Fatal(err)
					}
					check, err := (&source.Verifier{}).Verify(ctx, root.Source, entry.Recovery, signature, nil)
					if err != nil || check.SHA256 != entry.SHA256 {
						t.Fatal("source recovery bytes lost", err)
					}
				}
			})
		}
	}
}

func TestPruneEmptySourceDirs(t *testing.T) {
	rootDir := t.TempDir()
	nested := filepath.Join(rootDir, "Migration", "batch-1", "2026", "2026-02")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}
	keepDir := filepath.Join(rootDir, "Migration", "batch-2")
	if err := os.MkdirAll(keepDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keepDir, "sibling.jpg"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	pruneEmptySourceDirs(source.Root{Path: rootDir}, "Migration/batch-1/2026/2026-02/photo.jpg")

	if _, err := os.Stat(filepath.Join(rootDir, "Migration", "batch-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected empty Migration/batch-1 chain pruned, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(keepDir, "sibling.jpg")); err != nil {
		t.Fatalf("non-empty sibling dir must remain untouched: %v", err)
	}

	// Removing the last sibling and pruning removes Migration/ itself while leaving rootDir intact.
	if err := os.Remove(filepath.Join(keepDir, "sibling.jpg")); err != nil {
		t.Fatal(err)
	}
	pruneEmptySourceDirs(source.Root{Path: rootDir}, "Migration/batch-2/sibling.jpg")
	if _, err := os.Stat(filepath.Join(rootDir, "Migration")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected empty Migration dir pruned, stat err=%v", err)
	}
	if _, err := os.Stat(rootDir); err != nil {
		t.Fatalf("root directory must never be removed: %v", err)
	}
}
