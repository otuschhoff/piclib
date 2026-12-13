package runtimehost

import (
	"bytes"
	"context"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metasync"
)

func TestMetadataSynchronizationPreservationAndUndo(t *testing.T) {
	for _, jpegWrite := range []bool{false, true} {
		name := "sidecar"
		if jpegWrite {
			name = "jpeg"
		}
		t.Run(name, func(t *testing.T) {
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
			view, err := store.PhotoMetadata(ctx, observed.PhotoID)
			if err != nil {
				t.Fatal(err)
			}
			caption := "Explicit synchronization fixture"
			tags := []string{"Tag / flat", "Straße"}
			originalInfo, err := os.Stat(original)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.EditMetadata(ctx, observed.PhotoID, view.Photo.Revision, catalog.MetadataEdit{Description: &caption, Tags: &tags}); err != nil {
				t.Fatal(err)
			}
			tagPage, err := store.Tags(ctx, "Tag / flat", "", 100, false)
			if err != nil || len(tagPage.Tags) != 1 {
				t.Fatal(tagPage, err)
			}
			tag := tagPage.Tags[0]
			if _, err := store.ManageTag(ctx, tag.ID, tag.Revision, "rename", "Renamed / flat", "", 0); err != nil {
				t.Fatal(err)
			}
			afterCatalogInfo, err := os.Stat(original)
			if err != nil || !afterCatalogInfo.ModTime().Equal(originalInfo.ModTime()) {
				t.Fatal("catalog tags wrote an original", err)
			}
			before, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			input := MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, JPEG: jpegWrite, Description: true, Provenance: true, Tags: true}
			preview := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, input), 200))
			if preview.NewHash == "" || !preview.WriteApproved || preview.Target == "" {
				t.Fatal("incomplete preview", preview)
			}
			if !jpegWrite {
				if _, err := os.Stat(original + ".xmp"); !os.IsNotExist(err) {
					t.Fatal("preview mutated sidecar", err)
				}
			}
			apply := MetadataSyncApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true, ConflictsConfirmed: true, JPEGConsent: jpegWrite}
			withoutDecision := apply
			withoutDecision.ConflictsConfirmed = false
			client.call("POST", "/api/v1/sync/apply", jsonCommand(t, withoutDecision), 400).Body.Close()
			if jpegWrite {
				withoutJPEG := apply
				withoutJPEG.JPEGConsent = false
				client.call("POST", "/api/v1/sync/apply", jsonCommand(t, withoutJPEG), 400).Body.Close()
			}
			client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 200).Body.Close()
			op := waitOperation(t, store, input.RequestID, "completed")
			if op.Plan.Metadata == nil {
				t.Fatal("missing durable synchronization guard")
			}
			if jpegWrite {
				output, err := os.ReadFile(original)
				if err != nil {
					t.Fatal(err)
				}
				inspection, err := metasync.InspectJPEG(ctx, bytes.NewReader(output))
				if err != nil {
					t.Fatal(err)
				}
				if inspection.Metadata.Description == nil || *inspection.Metadata.Description != caption {
					t.Fatal("JPEG XMP was not synchronized")
				}
				if inspection.Metadata.Tags == nil || !slices.Equal(*inspection.Metadata.Tags, []string{"Renamed / flat", "Straße"}) {
					t.Fatal("stable renamed tags were not written to JPEG", inspection.Metadata.Tags)
				}
				want, err := metasync.FingerprintJPEG(ctx, bytes.NewReader(before))
				if err != nil {
					t.Fatal(err)
				}
				if err := metasync.VerifyJPEGPreservation(ctx, bytes.NewReader(output), want); err != nil {
					t.Fatal(err)
				}
				fresh, err := store.ObservedFile(ctx, id)
				if err != nil || fresh.SHA256 != preview.NewHash || fresh.ID != observed.ID || fresh.Revision <= observed.Revision {
					t.Fatal("JPEG observation did not update atomically", fresh, err)
				}
			} else {
				after, err := os.ReadFile(original)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("sidecar sync mutated original")
				}
				packet, err := os.ReadFile(original + ".xmp")
				if err != nil {
					t.Fatal(err)
				}
				metadata, err := metasync.ParseXMP(packet)
				if err != nil || metadata.Description == nil || *metadata.Description != caption {
					t.Fatal("XMP sidecar was not synchronized", err)
				}
				if metadata.Tags == nil || !slices.Equal(*metadata.Tags, []string{"Renamed / flat", "Straße"}) {
					t.Fatal("stable renamed tags were not written to sidecar", metadata.Tags)
				}
			}
			client.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: op.ID, Confirmed: true}), 200).Body.Close()
			waitOperation(t, store, op.ID, "undone")
			restored, err := os.ReadFile(original)
			if err != nil || !bytes.Equal(before, restored) {
				t.Fatal("metadata undo did not restore exact original bytes", err)
			}
			if !jpegWrite {
				if _, err := os.Stat(original + ".xmp"); !os.IsNotExist(err) {
					t.Fatal("new sidecar was not retired on undo", err)
				}
			}
		})
	}
}
