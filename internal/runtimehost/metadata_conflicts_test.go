package runtimehost

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metasync"
)

func TestMetadataSynchronizationExternalConflictAndExistingSidecarUndo(t *testing.T) {
	_, store, client, _, original, file := productionMediaHost(t)
	ctx := context.Background()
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
	packet := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:custom="urn:owned" custom:opaque="retained"><!--keep-comment--><dc:description>External caption</dc:description></rdf:Description></rdf:RDF></x:xmpmeta>`
	target := original + ".xmp"
	if err := os.WriteFile(target, []byte(packet), 0600); err != nil {
		t.Fatal(err)
	}
	input := MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, Description: true}
	preview := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, input), 200))
	if !strings.Contains(preview.Current, "External caption") {
		t.Fatal("external conflict value hidden", preview)
	}
	if err := os.WriteFile(target, []byte(strings.Replace(packet, "External caption", "Changed after preview", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	apply := MetadataSyncApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true, ConflictsConfirmed: true}
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 409).Body.Close()
	if err := os.WriteFile(target, []byte(packet), 0600); err != nil {
		t.Fatal(err)
	}
	input.RequestID = uuid.NewString()
	preview = decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, input), 200))
	apply.ID = input.RequestID
	apply.Token = preview.Token
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 200).Body.Close()
	waitOperation(t, store, input.RequestID, "completed")
	changed, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(changed), `custom:opaque="retained"`) || !strings.Contains(string(changed), "keep-comment") {
		t.Fatal("unrelated sidecar content lost")
	}
	if _, err := metasync.ParseXMP(changed); err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: input.RequestID, Confirmed: true}), 200).Body.Close()
	waitOperation(t, store, input.RequestID, "undone")
	restored, err := os.ReadFile(target)
	if err != nil || string(restored) != packet {
		t.Fatal("existing XMP undo was not byte-identical", err)
	}
}
