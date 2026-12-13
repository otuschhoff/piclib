package runtimehost

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestQueuedMetadataCatalogChangeFencesBeforeFilesystemWrite(t *testing.T) {
	h, store, client, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	if err := engine.Close(); err != nil {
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
	client.call("POST", "/api/v1/sync/preview", jsonCommand(t, MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, Rating: true}), 400).Body.Close()
	input := MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, Description: true}
	preview := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, input), 200))
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, MetadataSyncApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true, ConflictsConfirmed: true}), 200).Body.Close()
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTimezone(ctx, info.Revision, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	op, err := store.Operation(ctx, input.RequestID)
	if err != nil {
		t.Fatal(err)
	}
	worker := operations.Engine{Store: store, Library: h.root}
	if _, err := worker.Handler().Run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("queued stale metadata was not rejected before publication", err)
	}
	if _, err := os.Stat(original + ".xmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale metadata plan touched destination", err)
	}
}
