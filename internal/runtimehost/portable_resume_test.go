package runtimehost

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/preservation"
)

func TestPortableFrozenExportCancelRetryAndChangedSources(t *testing.T) {
	for _, name := range []string{"unchanged", "changed", "revoked"} {
		changed := name == "changed"
		t.Run(name, func(t *testing.T) {
			h, store, client, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			if err := engine.Close(); err != nil {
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
			input := PortableExportCommand{RequestID: uuid.NewString(), Photos: []string{string(observed.PhotoID)}, Scope: "all", OriginalMetadataConsent: true}
			initial := decodeResponse[PortableExportDTO](t, client.call("POST", "/api/v1/preservation/exports", jsonCommand(t, input), 200))
			if len(initial.Jobs) != 1 {
				t.Fatal("missing root file job", initial)
			}
			client.call("POST", "/api/v1/preservation/delete", jsonCommand(t, PreservationDeleteCommand{Kind: "export", ID: initial.ID, Confirmed: true}), 503).Body.Close()
			for _, dto := range initial.Jobs {
				id, err := catalog.ParseID(dto.ID)
				if err != nil {
					t.Fatal(err)
				}
				job, err := store.Job(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.ControlJob(ctx, id, job.Revision, false); err != nil {
					t.Fatal(err)
				}
			}
			if name == "revoked" {
				grant, err := store.AuthorizedRoot(ctx, observed.RootID)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.RevokeRoot(ctx, grant.ID, grant.Revision); err != nil {
					t.Fatal(err)
				}
				client.call("POST", "/api/v1/preservation/exports/"+initial.ID+"/resume", `{"originalMetadataConsent":true}`, 409).Body.Close()
				client.call("POST", "/api/v1/preservation/delete", jsonCommand(t, PreservationDeleteCommand{Kind: "export", ID: initial.ID, Confirmed: true}), 200).Body.Close()
				return
			}
			if changed {
				data, err := os.ReadFile(original)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(original, append(data, 0), 0600); err != nil {
					t.Fatal(err)
				}
			}
			client.call("POST", "/api/v1/preservation/exports/"+initial.ID+"/resume", `{"originalMetadataConsent":false}`, 400).Body.Close()
			fresh := &preservation.Service{Store: store, Library: h.root}
			if _, err := fresh.ResumeExport(ctx, initial.ID, true); err != nil {
				t.Fatal("resume persisted intent in new service", err)
			}
			resumed := decodeResponse[PortableExportDTO](t, client.call("POST", "/api/v1/preservation/exports/"+initial.ID+"/resume", `{"originalMetadataConsent":true}`, 200))
			if resumed.ID != initial.ID || resumed.Jobs[0].ID != initial.Jobs[0].ID {
				t.Fatal("resume allocated different copy job")
			}
			restarted, err := jobs.New(ctx, store, h.root, h.Invalidate, h.Preservation().ExportHandler())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := restarted.Close(); err != nil {
					t.Error(err)
				}
			})
			deadline := time.Now().Add(10 * time.Second)
			for {
				status, err := h.Preservation().ExportStatus(ctx, initial.ID)
				if err != nil {
					t.Fatal(err)
				}
				job := status.Jobs[0]
				if changed && job.Failed > 0 {
					if status.State == "completed" {
						t.Fatal("changed original exported without fresh verification")
					}
					if _, err := h.Preservation().OpenExport(ctx, initial.ID); err == nil {
						t.Fatal("changed original produced downloadable archive")
					}
					break
				}
				if !changed && status.State == "completed" && job.State == "completed" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("frozen retry failed to settle", status)
				}
				time.Sleep(10 * time.Millisecond)
			}
			inventory := decodeResponse[PreservationArtifactsDTO](t, client.call("GET", "/api/v1/preservation/artifacts", "", 200))
			if len(inventory.Exports) != 1 || !strings.EqualFold(inventory.Exports[0], initial.ID) {
				t.Fatal("retry not discoverable")
			}
			client.call("POST", "/api/v1/preservation/delete", jsonCommand(t, PreservationDeleteCommand{Kind: "export", ID: initial.ID, Confirmed: true}), 200).Body.Close()
		})
	}
}
