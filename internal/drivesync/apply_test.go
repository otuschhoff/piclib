package drivesync

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func syncInitial(t *testing.T, f *syncFixture) Plan {
	t.Helper()
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	return p
}
func remoteManifestEdit(t *testing.T, f *syncFixture, edit func(*Manifest)) {
	t.Helper()
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(f.provider.data[sel.ManifestID], &m); err != nil {
		t.Fatal(err)
	}
	edit(&m)
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	file := f.provider.files[sel.ManifestID]
	file.ETag = `"external-` + uuid.NewString() + `"`
	file.Size = int64(len(data))
	file.AppProperties = map[string]string{}
	f.provider.files[file.ID] = file
	f.provider.data[file.ID] = data
}
func TestMetadataOnlyRemoteMergeDoesNotReimportOrRewriteOriginal(t *testing.T) {
	f := fixture(t, true)
	selection := f.selection
	selection.Comments = true
	selection.Albums = true
	selection.Relationships = true
	var err error
	selection, err = f.service.SaveSelection(f.ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	f.selection = selection
	initial := syncInitial(t, f)
	remoteManifestEdit(t, f, func(m *Manifest) {
		m.Items[0].Metadata.Comments = []SyncComment{{ID: uuid.NewString(), Source: "Portable comment", Format: "plain", Author: "Remote collaborator"}}
		m.Items[0].Metadata.Albums = []SyncAlbum{{ID: "remote-album", Name: "Remote Album", Description: "Curated"}}
		m.Items[0].Metadata.Version.Title = "Edited portable title"
	})
	p, err := f.service.Preview(f.ctx, selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Items[0].Classification != "remote_changed" || p.Items[0].RemoteHash != p.Items[0].LocalHash {
		t.Fatalf("metadata classification %+v", p.Items)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	op, err := f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if op.State != "verified" {
		t.Fatalf("state=%s", op.State)
	}
	for _, checkpoint := range op.Progress {
		if checkpoint.OperationID != "" {
			t.Fatal("metadata-only merge reimported payload")
		}
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatalf("metadata merge duplicated payload: %+v %v", files, err)
	}
	comments, err := f.store.Comments(f.ctx, files[0].Photo)
	if err != nil || len(comments) != 1 || comments[0].Source != "Portable comment" {
		t.Fatalf("native comments %+v %v", comments, err)
	}
	albums, err := f.store.Albums(f.ctx)
	if err != nil || len(albums) != 1 || albums[0].Name != "Remote Album" {
		t.Fatalf("native albums %+v %v", albums, err)
	}
	next, err := f.service.Preview(f.ctx, selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.Items[0].Classification != "in_sync" {
		t.Fatalf("metadata normalization did not converge: %+v", next.Items)
	}
	if next.Items[0].LocalHash != initial.Items[0].LocalHash {
		t.Fatal("metadata merge rewrote original")
	}
}
func TestDeleteRequiresSeparateApprovalAndUsesRecoveryOrTrash(t *testing.T) {
	for _, name := range []string{"local-recovery", "remote-trash"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, true)
			syncInitial(t, f)
			sel, err := f.service.selection(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			var b Baseline
			for _, base := range sel.Baseline {
				b = base
			}
			choice := "recover-local"
			classification := "remote_missing"
			if name == "local-recovery" {
				delete(f.provider.files, b.RemoteID)
				delete(f.provider.data, b.RemoteID)
			} else {
				choice = "trash-remote"
				classification = "local_missing"
				if err := os.Remove(filepath.Join(f.root.Source.Path, b.Path)); err != nil {
					t.Fatal(err)
				}
			}
			p, err := f.service.Preview(f.ctx, sel.ID)
			if err != nil {
				t.Fatal(err)
			}
			if p.Items[0].Classification != classification {
				t.Fatalf("absence misclassified: %+v", p.Items)
			}
			request := ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true, Decisions: []Decision{{p.Items[0].Key, choice}}}
			if _, err := f.service.Apply(f.ctx, request); !errors.Is(err, ErrReview) {
				t.Fatalf("delete lacked separate approval: %v", err)
			}
			request.ApproveDeletes = true
			if _, err := f.service.Apply(f.ctx, request); err != nil {
				t.Fatal(err)
			}
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			if name == "local-recovery" {
				recovery := filepath.Join(f.root.Source.Path, sel.Subpath, ".piclib-recovery", "drive", p.ID, filepath.Base(b.Path))
				data, err := os.ReadFile(recovery)
				if err != nil || hash(data) != b.Hash {
					t.Fatalf("local recovery bytes lost: %v", err)
				}
				files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
				if err != nil || len(files) != 0 {
					t.Fatalf("recovered file still active: %+v %v", files, err)
				}
			} else {
				if !f.provider.files[b.RemoteID].Trashed {
					t.Fatal("remote was not trashed")
				}
				if _, ok := f.provider.data[b.RemoteID]; !ok {
					t.Fatal("remote permanently deleted")
				}
			}
			verified, err := f.service.Preview(f.ctx, sel.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(verified.Items) != 1 || verified.Items[0].Classification != "tombstone_verified" {
				t.Fatalf("durable tombstone not converged: %+v", verified)
			}
			verified = f.approve(t, verified, "verify")
			if err := f.service.Run(f.ctx, verified.ID, nil); err != nil {
				t.Fatalf("tombstone verification: %v", err)
			}
		})
	}
}
func TestRemoteRenameRequiresApprovalAndRetainsFileIdentity(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	var baseline Baseline
	for _, b := range sel.Baseline {
		baseline = b
	}
	remote := f.provider.files[baseline.RemoteID]
	remote.Name = "renamed.jpg"
	remote.ETag = `"remote-rename"`
	remote.AppProperties = map[string]string{}
	f.provider.files[remote.ID] = remote
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Items[0].Classification != "remote_renamed" {
		t.Fatalf("rename mistaken for delete: %+v", p.Items)
	}
	in := ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true, Decisions: []Decision{{p.Items[0].Key, "rename-local"}}}
	if _, err := f.service.Apply(f.ctx, in); !errors.Is(err, ErrReview) {
		t.Fatal("rename approval omitted")
	}
	in.ApproveRenames = true
	if _, err := f.service.Apply(f.ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 || files[0].ID != baseline.File || !strings.HasSuffix(files[0].Path, "renamed.jpg") {
		t.Fatalf("rename lost native identity: %+v %v", files, err)
	}
}
func TestUnapprovedManifestEditsAndPostApprovalCollaboratorConflict(t *testing.T) {
	for _, name := range []string{"privacy-consent", "stale-manifest"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, true)
			syncInitial(t, f)
			if name == "privacy-consent" {
				remoteManifestEdit(t, f, func(m *Manifest) {
					m.Items[0].Metadata.Comments = []SyncComment{{ID: uuid.NewString(), Source: "secret-shaped annotation", Format: "plain", Author: "Someone"}}
				})
				if _, err := f.service.Preview(f.ctx, f.selection.ID); !errors.Is(err, ErrReview) {
					t.Fatalf("nonconsented metadata accepted: %v", err)
				}
				return
			}
			p, err := f.service.Preview(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			p = f.approve(t, p, "verify")
			remoteManifestEdit(t, f, func(m *Manifest) { m.Generation++ })
			before := f.provider.uploads
			if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, ErrReview) {
				t.Fatalf("collaborator metadata change ignored: %v", err)
			}
			if f.provider.uploads != before {
				t.Fatal("stale manifest mutated payload")
			}
		})
	}
}
func TestDisconnectCancelsDerivedNativeImports(t *testing.T) {
	f := fixture(t, false)
	data := []byte("fixture:remote image")
	f.provider.files["remote"] = driveprovider.File{ID: "remote", Name: "remote.jpg", Parents: []string{"folder"}, Size: int64(len(data)), OwnedByMe: true, ETag: `"1"`}
	f.provider.data["remote"] = data
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}

	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	p, err = f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Disconnect(f.ctx); err != nil {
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
		if _, err := f.service.cfg.Operations.Handler().Run(f.ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
			t.Fatal("disconnected native import published")
		}
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 0 {
		t.Fatalf("disconnect mutated selected root: %+v %v", files, err)
	}
}
