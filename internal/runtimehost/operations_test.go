package runtimehost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
)

func waitOperation(t *testing.T, store *catalog.Store, id, state string) catalog.Operation {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		op, err := store.Operation(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if op.State == state {
			job, err := store.Job(context.Background(), *op.Job)
			if err != nil {
				t.Fatal(err)
			}
			if job.State == "completed" {
				return op
			}
		}
		if op.State == "needs_review" || time.Now().After(deadline) {
			t.Fatalf("operation did not reach %s: %+v", state, op)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func jsonCommand(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestApprovedOrganizationAndConditionalUndo(t *testing.T) {
	for _, mode := range []string{"copy", "move"} {
		t.Run(mode, func(t *testing.T) {
			_, store, client, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			destPath := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(destPath, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, destPath)
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, store, dest)
			if mode == "move" {
				managedRootID(t, store, file.RootID)
			}
			if err := os.WriteFile(original+".xmp", []byte("<xmp>synthetic metadata</xmp>"), 0600); err != nil {
				t.Fatal(err)
			}
			fileID, err := catalog.ParseID(file.ID)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := store.ObservedFile(ctx, fileID)
			if err != nil {
				t.Fatal(err)
			}
			preview := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, RootID: string(dest.ID), Prefix: "Organized"}
			plan := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", jsonCommand(t, preview), 200))
			for _, item := range plan.Items {
				if len(item.Errors) > 0 {
					t.Fatalf("fixture plan blocked: %+v", item)
				}
			}
			preview.Token = plan.Token
			command := OrganizationApplyCommand{Preview: preview, RequestID: uuid.NewString(), Mode: mode, Confirmed: true}
			client.call("POST", "/api/v1/organization/apply", jsonCommand(t, command), 400).Body.Close()
			roots, err := store.AuthorizedRoots(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, root := range roots {
				if root.Kind != "managed" {
					continue
				}
				approval := WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}
				client.call("POST", "/api/v1/operations/approval", jsonCommand(t, approval), 200).Body.Close()
			}
			command.Confirmed = false
			client.call("POST", "/api/v1/organization/apply", jsonCommand(t, command), 400).Body.Close()
			command.Confirmed = true
			out := decodeResponse[OperationDTO](t, client.call("POST", "/api/v1/organization/apply", jsonCommand(t, command), 200))
			client.call("POST", "/api/v1/organization/apply", jsonCommand(t, command), 200).Body.Close()
			op := waitOperation(t, store, out.ID, "completed")
			if len(op.Plan.Files) != 2 {
				t.Fatal("sidecar not included")
			}
			for _, entry := range op.Plan.Files {
				if _, err := os.Stat(filepath.Join(destPath, entry.Destination)); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "copy" {
				if _, err := os.Stat(original); err != nil {
					t.Fatal(err)
				}
			} else if !errorsIsNotExist(original) {
				t.Fatal("move source was not retained in recovery")
			}
			undo := OperationCommand{ID: op.ID, Confirmed: true}
			client.call("POST", "/api/v1/operations/undo", jsonCommand(t, undo), 200).Body.Close()
			waitOperation(t, store, out.ID, "undone")
			if _, err := os.Stat(original); err != nil {
				t.Fatal("original not restored", err)
			}
			if _, err := os.Stat(original + ".xmp"); err != nil {
				t.Fatal("sidecar not restored", err)
			}
			for _, entry := range op.Plan.Files {
				if !errorsIsNotExist(filepath.Join(destPath, entry.Destination)) {
					t.Fatal("undo target remains")
				}
			}
		})
	}
}
func errorsIsNotExist(name string) bool { _, err := os.Stat(name); return os.IsNotExist(err) }
