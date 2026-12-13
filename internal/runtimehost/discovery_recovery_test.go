package runtimehost

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestDiscoveryImportResumesCopyReuseAndCancellationAfterReopen(t *testing.T) {
	for _, mode := range []string{"copy", "reuse", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			library := filepath.Join(t.TempDir(), "library")
			h, s, c, engine, original, file := productionMediaHost(t, library)
			ctx := context.Background()
			before, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			stamp, err := os.Stat(original)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := s.ObservedFile(ctx, catalog.ID(file.ID))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			root, err := engine.Authorize(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			c.call("POST", "/api/v1/roots/manage", jsonCommand(t, RootManageCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Action: "managed", Confirmed: true}), 200).Body.Close()
			root, err = s.AuthorizedRoot(ctx, root.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetWriteAuthority(ctx, root.ID, root.Revision, true); err != nil {
				t.Fatal(err)
			}
			queue := func() string {
				input := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, Files: []string{file.ID}, RootID: string(root.ID), Prefix: "Recovered"}
				preview := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 200))
				if !preview.CanApply {
					t.Fatal(preview)
				}
				input.Token = preview.Token
				id := uuid.NewString()
				c.call("POST", "/api/v1/organization/apply", jsonCommand(t, OrganizationApplyCommand{Preview: input, RequestID: id, Mode: "copy", Confirmed: true}), 200).Body.Close()
				return id
			}
			if mode == "reuse" {
				waitOperation(t, s, queue(), "completed")
			}
			if err := engine.Close(); err != nil {
				t.Fatal(err)
			}
			id := queue()
			op, err := s.Operation(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			cut := "cataloged"
			injected := errors.New("discovery interruption")
			if mode == "reuse" {
				cut = "reuse_cataloged"
			}
			if mode == "cancel" {
				cut = "before_copy"
				injected = context.Canceled
			}
			worker := &operations.Engine{Store: s, Library: h.operations.Library, Fault: func(stage string, _ int) error {
				if stage == cut {
					return injected
				}
				return nil
			}}
			item := catalog.JobItem{JobID: *op.Job}
			if _, err := worker.Handler().Run(ctx, source.Root{}, item, nil); !errors.Is(err, injected) {
				t.Fatal("checkpoint did not interrupt", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := catalog.Open(ctx, library)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			worker.Store = reopened
			worker.Fault = nil
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := worker.Handler().Run(ctx, source.Root{}, item, nil); err != nil {
					t.Fatal("recovery failed", err)
				}
			}
			recovered, err := reopened.Operation(ctx, id)
			if err != nil || recovered.State != "completed" || recovered.Plan.Files[0].Reuse != (mode == "reuse") {
				t.Fatal(recovered, err)
			}
			locations, err := reopened.PhotoFiles(ctx, observed.PhotoID)
			if err != nil || len(locations) != 2 {
				t.Fatal("restart duplicated photo/file identity", locations, err)
			}
			after, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(original)
			if err != nil || sha256.Sum256(before) != sha256.Sum256(after) || !stamp.ModTime().Equal(info.ModTime()) {
				t.Fatal("restart changed unmanaged original", err)
			}
		})
	}
}
