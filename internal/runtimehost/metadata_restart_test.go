package runtimehost

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestMetadataHardCrashHelper(t *testing.T) {
	library := os.Getenv("PICLIB_METADATA_CRASH_LIBRARY")
	if library == "" {
		return
	}
	ctx := context.Background()
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	op, err := store.Operation(ctx, os.Getenv("PICLIB_METADATA_CRASH_ID"))
	if err != nil {
		t.Fatal(err)
	}
	engine := operations.Engine{Store: store, Library: library, Fault: func(stage string, _ int) error {
		if stage == os.Getenv("PICLIB_METADATA_CRASH_STAGE") {
			os.Exit(99)
		}
		return nil
	}}
	_, item, err := store.ClaimJobItem(ctx, catalog.OperationKind, "io")
	if err != nil || item.JobID != *op.Job {
		t.Fatal("claim metadata crash item", err)
	}
	if _, err := engine.Handler().Run(ctx, source.Root{}, item, nil); err != nil {
		t.Fatal(err)
	}
}
func TestMetadataAbruptRestartForwardAndInverse(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stages := []string{"backup_temporary", "backup_verified", "temporary", "verified", "published", "before_catalog"}
	for _, jpeg := range []bool{false, true} {
		for _, undo := range []bool{false, true} {
			for _, stage := range stages {
				name := "sidecar"
				if jpeg {
					name = "jpeg"
				}
				if undo {
					name += "/undo"
				}
				name += "/" + stage
				t.Run(name, func(t *testing.T) {
					library := filepath.Join(t.TempDir(), "library")
					h, store, client, _, original, file := productionMediaHost(t, library)
					ctx := context.Background()
					if err := h.jobs.Close(); err != nil {
						t.Fatal(err)
					}
					id, err := catalog.ParseID(file.ID)
					if err != nil {
						t.Fatal(err)
					}
					observed, err := store.ObservedFile(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					grant, err := store.AuthorizedRoot(ctx, observed.RootID)
					if err != nil {
						t.Fatal(err)
					}
					grant = managedTestRoot(t, store, grant)
					if err := store.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err != nil {
						t.Fatal(err)
					}
					target := original
					if !jpeg {
						target += ".xmp"
						packet := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:description>Owned original XMP</dc:description></rdf:Description></rdf:RDF></x:xmpmeta>`
						if err := os.WriteFile(target, []byte(packet), 0600); err != nil {
							t.Fatal(err)
						}
					}
					before, err := os.ReadFile(target)
					if err != nil {
						t.Fatal(err)
					}
					input := MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, JPEG: jpeg, Description: true}
					preview := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, input), 200))
					client.call("POST", "/api/v1/sync/apply", jsonCommand(t, MetadataSyncApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true, ConflictsConfirmed: true, JPEGConsent: jpeg}), 200).Body.Close()
					op, err := store.Operation(ctx, input.RequestID)
					if err != nil {
						t.Fatal(err)
					}
					engine := operations.Engine{Store: store, Library: library}
					run := func(database *catalog.Store) {
						t.Helper()
						_, item, err := database.ClaimJobItem(ctx, catalog.OperationKind, "io")
						if err != nil || item.JobID != *op.Job {
							t.Fatal("claim metadata item", err)
						}
						result, err := engine.Handler().Run(ctx, source.Root{}, item, nil)
						if err != nil {
							t.Fatal("reconcile metadata item", err)
						}
						if err := database.FinishJobItem(ctx, item, result, nil, false); err != nil {
							t.Fatal(err)
						}
					}
					if undo {
						run(store)
						op, err = store.QueueOperationUndo(ctx, op.ID)
						if err != nil {
							t.Fatal(err)
						}
					}
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
					point := "metadata_"
					if undo {
						point += "undo_"
					}
					point += stage
					child := exec.Command(executable, "-test.run=^TestMetadataHardCrashHelper$")
					child.Env = append(os.Environ(), "PICLIB_METADATA_CRASH_LIBRARY="+library, "PICLIB_METADATA_CRASH_ID="+op.ID, "PICLIB_METADATA_CRASH_STAGE="+point)
					output, err := child.CombinedOutput()
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 99 {
						t.Fatalf("metadata boundary did not abruptly interrupt: %v: %s", err, output)
					}
					reopened, err := catalog.Open(ctx, library)
					if err != nil {
						t.Fatal(err)
					}
					defer reopened.Close()
					engine.Store = reopened
					if err := reopened.RecoverJobs(ctx); err != nil {
						t.Fatal(err)
					}
					run(reopened)
					current, err := reopened.Operation(ctx, op.ID)
					if err != nil {
						t.Fatal(err)
					}
					if undo {
						if current.State != "undone" {
							t.Fatal("undo not durably completed", current.State)
						}
					} else {
						if current.State != "completed" {
							t.Fatal("forward write not durably completed", current.State)
						}
						current, err = reopened.QueueOperationUndo(ctx, op.ID)
						if err != nil {
							t.Fatal(err)
						}
						op = current
						run(reopened)
					}
					after, err := os.ReadFile(target)
					if err != nil || string(after) != string(before) {
						t.Fatal("original metadata bytes lost across abrupt restart", err)
					}
				})
			}
		}
	}
}
