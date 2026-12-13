package drivesync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func finishNativeImports(t *testing.T, f *syncFixture, id string) {
	t.Helper()
	p, err := f.service.plan(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, checkpoint := range p.Progress {
		if checkpoint.OperationID == "" {
			continue
		}
		op, err := f.store.Operation(f.ctx, checkpoint.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if op.State == "completed" {
			continue
		}
		if _, err := f.service.cfg.Operations.Handler().Run(f.ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
	}
}
func TestKeepRemoteAndKeepBothPreserveOldLocalBytesAndConverge(t *testing.T) {
	for _, choice := range []string{"keep-remote", "keep-both"} {
		t.Run(choice, func(t *testing.T) {
			f := fixture(t, true)
			syncInitial(t, f)
			sel, err := f.service.selection(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			var before Baseline
			for _, b := range sel.Baseline {
				before = b
			}
			incoming := []byte("fixture:changed remotely")
			r := f.provider.files[before.RemoteID]
			r.ETag = `"external-payload"`
			r.AppProperties = map[string]string{}
			r.Size = int64(len(incoming))
			f.provider.files[r.ID] = r
			f.provider.data[r.ID] = incoming
			p, err := f.service.Preview(f.ctx, sel.ID)
			if err != nil {
				t.Fatal(err)
			}
			if p.Items[0].Classification != "remote_changed" {
				t.Fatalf("payload change: %+v", p.Items)
			}
			p = f.approve(t, p, choice)
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			finishNativeImports(t, f, p.ID)
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			old, err := os.ReadFile(filepath.Join(f.root.Source.Path, before.Path))
			if err != nil || hash(old) != before.Hash {
				t.Fatal("old local version overwritten")
			}
			next, err := f.service.Preview(f.ctx, sel.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if choice == "keep-both" {
				want = 2
			}
			if len(next.Items) != want {
				t.Fatalf("%s produced %d selected items, want %d", choice, len(next.Items), want)
			}
			for _, i := range next.Items {
				if i.Classification != "in_sync" {
					t.Fatalf("%s did not converge: %+v", choice, next.Items)
				}
			}
		})
	}
}
func TestInterruptedStageAndManifestPublicationReconcileAfterRestart(t *testing.T) {
	for _, stage := range []string{"download_chunk", "manifest_published", "local_renamed"} {
		t.Run(stage, func(t *testing.T) {
			f := fixture(t, stage != "download_chunk")
			var p Plan
			var err error
			switch stage {
			case "download_chunk":
				data := []byte("fixture:staging crash")
				f.provider.files["remote"] = driveprovider.File{ID: "remote", Name: "remote.jpg", Parents: []string{"folder"}, Size: int64(len(data)), OwnedByMe: true, ETag: `"stage-1"`}
				f.provider.data["remote"] = data
				p, err = f.service.Preview(f.ctx, f.selection.ID)
				if err != nil {
					t.Fatal(err)
				}
				p = f.approve(t, p, "keep-remote")
			case "manifest_published":
				p, err = f.service.Preview(f.ctx, f.selection.ID)
				if err != nil {
					t.Fatal(err)
				}
				p = f.approve(t, p, "keep-local")
			case "local_renamed":
				syncInitial(t, f)
				sel, err := f.service.selection(f.ctx, f.selection.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, b := range sel.Baseline {
					delete(f.provider.files, b.RemoteID)
					delete(f.provider.data, b.RemoteID)
				}
				p, err = f.service.Preview(f.ctx, f.selection.ID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.service.Apply(f.ctx, ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true, ApproveDeletes: true, Decisions: []Decision{{p.Items[0].Key, "recover-local"}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			injected := errors.New("injected crash boundary")
			f.service.cfg.Fault = func(point string) error {
				if point == stage {
					return injected
				}
				return nil
			}
			if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, injected) {
				t.Fatalf("fault not reached: %v", err)
			}
			// New service, same catalog, approved intent and private staging.
			cfg := f.service.cfg
			cfg.Fault = nil
			f.service = &Service{cfg: cfg, provider: f.provider, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			if stage == "download_chunk" {
				finishNativeImports(t, f, p.ID)
				if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
					t.Fatal(err)
				}
			}
			current, err := f.service.plan(f.ctx, p.ID)
			if err != nil || current.State != "verified" {
				t.Fatalf("recovery state=%s %v", current.State, err)
			}
			if stage == "manifest_published" && f.provider.uploads != 2 {
				t.Fatalf("manifest retry duplicated network publication: %d", f.provider.uploads)
			}
		})
	}
}
func TestSidecarRemoteChangeUsesRecoverableNativeMetadataOperation(t *testing.T) {
	f := fixture(t, true)
	packet := func(rating string) []byte {
		return []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><r:RDF xmlns:r="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><r:Description r:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><xmp:Rating>` + rating + `</xmp:Rating></r:Description></r:RDF></x:xmpmeta>`)
	}
	original := packet("1")
	name := filepath.Join(f.root.Source.Path, "Photos", "original.jpg.xmp")
	if err := os.WriteFile(name, original, 0600); err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range sel.Baseline {
		if filepath.Ext(b.Path) == ".xmp" {
			found = true
			remote := f.provider.files[b.RemoteID]
			remote.ETag = `"sidecar-external"`
			remote.AppProperties = map[string]string{}
			changed := packet("5")
			remote.Size = int64(len(changed))
			f.provider.files[remote.ID] = remote
			f.provider.data[remote.ID] = changed
		}
	}
	if !found {
		t.Fatal("associated sidecar excluded from payload inventory")
	}
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	finishNativeImports(t, f, p.ID)
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil || string(data) != string(packet("5")) {
		t.Fatalf("sidecar not replaced through native operation: %v", err)
	}
	var native catalog.Operation
	current, err := f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, checkpoint := range current.Progress {
		if checkpoint.OperationID != "" {
			native, err = f.store.Operation(f.ctx, checkpoint.OperationID)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if native.Plan.Metadata == nil || native.Plan.Metadata.JPEG {
		t.Fatal("sidecar bypassed native recovery guard")
	}
	recovered, err := os.ReadFile(filepath.Join(f.root.Source.Path, native.Plan.Files[0].Recovery))
	if err != nil || string(recovered) != string(original) {
		t.Fatal("prior sidecar recovery missing")
	}
}
