package drivesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestApprovedTagsActualServiceRoundtripRestartAndOriginalPreservation(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	file := files[0]
	original := filepath.Join(f.root.Source.Path, "Photos", "original.jpg")
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := f.store.Photo(f.ctx, file.Photo)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.store.PutMetadata(f.ctx, photo.Revision, catalog.Metadata{Subject: catalog.Subject{Photo: file.Photo, Version: &file.Version, Representation: &file.Representation}, Field: "tags", Value: json.RawMessage(`["Scoped source"]`), SourceKind: "embedded", SourceRef: "file:synthetic-tag-source", SourceRevision: "1", Accepted: true})
	if err != nil {
		t.Fatal(err)
	}
	photo, err = f.store.Photo(f.ctx, file.Photo)
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{"Straße", "unrelated"}
	if err := f.store.EditMetadata(f.ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	unconsented, err := f.service.metadata(f.ctx, f.selection, file)
	if err != nil || unconsented.Tags != nil {
		t.Fatal("tags crossed consent boundary", unconsented, err)
	}
	selection := f.selection
	selection.Tags = true
	f.selection, err = f.service.SaveSelection(f.ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	page, err := f.store.TagSelection(f.ctx, []catalog.ID{photo.ID}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var stable catalog.Tag
	for _, t := range page.Tags {
		if t.Label == "Straße" {
			stable = t.Tag
		}
	}
	if stable.ID == "" {
		t.Fatal("native tag identity absent")
	}
	renamed, err := f.store.ManageTag(f.ctx, stable.ID, stable.Revision, "rename", "Local renamed", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	uploads := f.provider.uploads
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	hasTagChange := false
	for _, change := range p.Items[0].FieldChanges {
		if change.Field == "tag:"+string(stable.ID) {
			hasTagChange = true
		}
	}
	if !hasTagChange {
		t.Fatal("tag rename omitted from real sync impact", p.Items[0].FieldChanges)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if f.provider.uploads != uploads+1 {
		t.Fatal("catalog tag rename rewrote/uploaded a payload")
	}
	remoteManifestEdit(t, f, func(m *Manifest) {
		if m.Items[0].Metadata.Tags == nil {
			t.Fatal("approved manifest omitted tags")
		}
		for i := range *m.Items[0].Metadata.Tags {
			if (*m.Items[0].Metadata.Tags)[i].ID == string(stable.ID) {
				(*m.Items[0].Metadata.Tags)[i].Label = "Remote renamed"
			}
		}
	})
	p, err = f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	current, err := f.store.Tag(f.ctx, stable.ID)
	if err != nil || current.Label != "Remote renamed" || current.Revision <= renamed.Tag.Revision {
		t.Fatal("remote rename lost stable identity", current, err)
	}
	native, err := f.service.metadata(f.ctx, f.selection, file)
	if err != nil || native.Tags == nil || len(*native.Tags) != 2 {
		t.Fatal(native, err)
	}
	identities := []string{}
	for _, tag := range *native.Tags {
		identities = append(identities, tag.ID)
	}
	if !slices.Contains(identities, string(stable.ID)) {
		t.Fatal("stable portable tag IDs not reexported", identities)
	}
	source, err := f.store.MetadataValues(f.ctx, catalog.Subject{Photo: file.Photo, Version: &file.Version, Representation: &file.Representation}, "tags")
	if err != nil || len(source) != 1 || string(source[0].Value) != `["Scoped source"]` || !source[0].Accepted {
		t.Fatal("scoped source keywords overwritten", source, err)
	}
	// Missing tags in an older manifest is not an approved clear operation.
	legacy := native
	legacy.Tags = nil
	if err := f.service.mergeMetadata(f.ctx, f.selection, file.ID, &legacy, nil); err != nil {
		t.Fatal(err)
	}
	actual, err := f.service.metadata(f.ctx, f.selection, file)
	if err != nil || actual.Tags == nil || len(*actual.Tags) != 2 {
		t.Fatal("legacy metadata erased explicit tags", actual, err)
	}
	p, err = f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	restarted := &Service{cfg: f.service.cfg, provider: f.provider, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	p, err = restarted.Preview(f.ctx, f.selection.ID)
	if err != nil || p.Items[0].Classification != "in_sync" {
		t.Fatal("tag sync baseline lost on restart", p.Items, err)
	}
	after, err := os.ReadFile(original)
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("tag sync changed original bytes", err)
	}
	afterInfo, err := os.Stat(original)
	if err != nil || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("tag sync changed original mtime", err)
	}
}

func TestDriveTagsRejectUnconsentedAndReviewedAssignmentConflicts(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	in := []SyncTag{{"portable-tag", "Incoming"}}
	remote := Metadata{Tags: &in}
	if err := f.service.mergeMetadata(f.ctx, f.selection, files[0].ID, &remote, nil); !errors.Is(err, ErrReview) {
		t.Fatal("unconsented catalog tags accepted", err)
	}
	sel := f.selection
	sel.Tags = true
	f.selection, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	err = f.service.mergeMetadata(f.ctx, f.selection, files[0].ID, &remote, func() error {
		p, err := f.store.Photo(f.ctx, files[0].Photo)
		if err != nil {
			return err
		}
		tags := []string{"Concurrent unrelated"}
		return f.store.EditMetadata(f.ctx, p.ID, p.Revision, catalog.MetadataEdit{Tags: &tags})
	})
	if !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("reviewed remote tags overwrote concurrent assignment", err)
	}
	p, err := f.store.PhotoMetadata(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	if err := json.Unmarshal(p.Fields[2].Selection.Value.Value, &labels); err != nil || !slices.Equal(labels, []string{"Concurrent unrelated"}) {
		t.Fatal("conflicting assignments lost", labels, err)
	}
	for range 2 {
		if err := f.service.mergeMetadata(f.ctx, f.selection, files[0].ID, &remote, nil); err != nil {
			t.Fatal(err)
		}
		actual, err := f.service.metadata(f.ctx, f.selection, files[0])
		if err != nil || actual.Tags == nil || (*actual.Tags)[0].ID != "portable-tag" {
			t.Fatal("namespaced portable identity changed", actual, err)
		}
	}
	// Same folded labels with two distinct remote IDs require explicit review.
	in = append(in, SyncTag{"different-id", "INCOMING"})
	if err := f.service.mergeMetadata(f.ctx, f.selection, files[0].ID, &remote, nil); !errors.Is(err, ErrReview) {
		t.Fatal("implicit remote normalization merge", err)
	}
}
