package runtimehost

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestPortableExportImportPhysicalRoundTrip(t *testing.T) {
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
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:custom="urn:owned-fixture" custom:opaque="retained"/></rdf:RDF></x:xmpmeta>`)
	if err := os.WriteFile(original+".xmp", sidecar, 0600); err != nil {
		t.Fatal(err)
	}
	input := PortableExportCommand{RequestID: uuid.NewString(), Photos: []string{string(observed.PhotoID)}, Scope: "all", Versions: []string{}, Sidecars: true}
	client.call("POST", "/api/v1/preservation/exports", jsonCommand(t, input), 400).Body.Close()
	input.OriginalMetadataConsent = true
	export := decodeResponse[PortableExportDTO](t, client.call("POST", "/api/v1/preservation/exports", jsonCommand(t, input), 200))
	deadline := time.Now().Add(10 * time.Second)
	for {
		settled := export.State == "completed"
		for _, job := range export.Jobs {
			if job.State != "completed" {
				settled = false
			}
			if job.Failed != 0 {
				t.Fatalf("export file job failed despite archive state: %+v", job)
			}
		}
		if settled {
			break
		}
		if time.Now().After(deadline) || export.State == "needs_review" {
			t.Fatalf("export did not complete: %+v", export)
		}
		time.Sleep(15 * time.Millisecond)
		export = decodeResponse[PortableExportDTO](t, client.call("GET", "/api/v1/preservation/exports/"+input.RequestID, "", 200))
	}
	response := client.call("GET", "/api/v1/preservation/exports/"+input.RequestID+"/download", "", 200)
	directory := t.TempDir()
	library := filepath.Join(directory, "catalog")
	originals := filepath.Join(directory, "originals")
	manifest, err := preservation.RestorePortable(ctx, response.Body, library, originals, preservation.RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if manifest.Library == "" || len(manifest.Members) != 2 {
		t.Fatal("missing portable inventory", manifest)
	}
	restored, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	fresh, err := restored.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	root, err := source.Authorize(filepath.Join(originals, "root-"+string(fresh.RootID)), library)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := restored.AuthorizeRoot(ctx, root)
	if err != nil || grant.ID != fresh.RootID {
		t.Fatal("portable root identity/path did not survive fresh authorization", grant, err)
	}
	data, err := os.ReadFile(filepath.Join(root.Path, filepath.FromSlash(fresh.RelativePath)))
	if err != nil || !bytes.Equal(data, before) {
		t.Fatal("portable original differs", err)
	}
	xmp, err := os.ReadFile(filepath.Join(root.Path, filepath.FromSlash(fresh.RelativePath)) + ".xmp")
	if err != nil || !bytes.Equal(xmp, sidecar) {
		t.Fatal("portable sidecar differs", err)
	}
	if fresh.ID != observed.ID || fresh.PhotoID != observed.PhotoID || fresh.SHA256 != observed.SHA256 {
		t.Fatal("portable identity or hash changed")
	}
	after, err := os.ReadFile(original)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("export modified source", err)
	}
}
