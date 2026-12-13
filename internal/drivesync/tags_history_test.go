package drivesync

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestApprovedTagsActualServiceRemovalHistoryRestoresOnlyLogicalEdges(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	file := files[0]
	path := filepath.Join(f.root.Source.Path, "Photos", "original.jpg")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	originalInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.store.Photo(f.ctx, file.Photo)
	if err != nil {
		t.Fatal(err)
	}
	scope := catalog.Subject{Photo: file.Photo, Version: &file.Version, Representation: &file.Representation}
	if _, err := f.store.PutMetadata(f.ctx, p.Revision, catalog.Metadata{Subject: scope, Field: "tags", Value: json.RawMessage(`["retained source keyword"]`), SourceKind: "embedded", SourceRef: "file:synthetic-history", SourceRevision: "1", Accepted: true}); err != nil {
		t.Fatal(err)
	}
	p, err = f.store.Photo(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{"removed remotely", "kept"}
	if err := f.store.EditMetadata(f.ctx, p.ID, p.Revision, catalog.MetadataEdit{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	dictionary, err := f.store.Tags(f.ctx, "removed remotely", "", 100, false)
	if err != nil || len(dictionary.Tags) != 1 {
		t.Fatal(dictionary, err)
	}
	removed := dictionary.Tags[0]
	selection := f.selection
	selection.Tags = true
	f.selection, err = f.service.SaveSelection(f.ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	remoteManifestEdit(t, f, func(m *Manifest) {
		tags := slices.DeleteFunc(*m.Items[0].Metadata.Tags, func(tag SyncTag) bool { return tag.ID == string(removed.ID) })
		m.Items[0].Metadata.Tags = &tags
	})
	preview, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	preview = f.approve(t, preview, "keep-remote")
	if err := f.service.Run(f.ctx, preview.ID, nil); err != nil {
		t.Fatal(err)
	}
	removed, err = f.store.Tag(f.ctx, removed.ID)
	if err != nil || removed.Assigned != 0 {
		t.Fatal(removed, err)
	}
	history, err := f.store.TagHistory(f.ctx, removed.ID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	latest := history.History[len(history.History)-1]
	if latest.Action != "replace" {
		t.Fatal("actual service did not persist scoped assignment recovery", latest)
	}
	if _, err := f.store.RestoreTagHistory(f.ctx, removed.ID, latest.ID, removed.Revision); err != nil {
		t.Fatal("actual service captured a pre-commit photo fence", err)
	}
	memberships, err := f.store.TagSelection(f.ctx, []catalog.ID{p.ID}, "", 100)
	if err != nil || len(memberships.Tags) != 2 {
		t.Fatal("recovery flattened source or lost unrelated assignment", memberships, err)
	}
	source, err := f.store.MetadataValues(f.ctx, scope, "tags")
	if err != nil || len(source) != 1 || !source[0].Accepted || string(source[0].Value) != `["retained source keyword"]` {
		t.Fatal("service/recovery changed scoped provenance", source, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("service/recovery changed original", err)
	}
	afterInfo, err := os.Stat(path)
	if err != nil || !afterInfo.ModTime().Equal(originalInfo.ModTime()) {
		t.Fatal("service/recovery changed original mtime", err)
	}
}
