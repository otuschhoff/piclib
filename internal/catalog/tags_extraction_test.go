package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestTagsDeletedIdentityDoesNotResurrectFromReadsOrRefreshedScopedExtraction(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p, v, r, _, file := testGraph(t, s)
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, Field: "tags", Value: json.RawMessage(`["Café","source only"]`), SourceKind: "embedded", SourceRef: "file:" + string(file.ID), SourceRevision: "old", Accepted: true})
	editTagLabelsForTest(t, s, p.ID, []string{"Café", "explicit kept"})
	tag := tagByLabelForTest(t, s, "Café")
	deleted, err := s.ManageTag(ctx, tag.ID, tag.Revision, "delete", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.PhotoMetadata(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
		if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"explicit kept"}) {
			t.Fatal("read resurrected deleted identity", got)
		}
	}
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return putExtraction(ctx, tx, file.ID, p.ID, v.ID, r.ID, "refreshed", Extraction{Metadata: json.RawMessage(`{"tags":{"XMP:Subject":["CAFÉ","source new"]}}`)})
	}); err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"explicit kept"}) {
		t.Fatal("extraction silently assigned deleted source keyword", got)
	}
	values, err := s.MetadataValues(ctx, Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, "tags")
	if err != nil || len(values) != 2 {
		t.Fatal("delete/extraction dropped prior scoped provenance", values, err)
	}
	for _, value := range values {
		if value.SourceRevision == "old" && (value.Accepted || string(value.Value) != `["Café","source only"]`) ||
			value.SourceRevision == "refreshed" && (!value.Accepted || string(value.Value) != `["CAFÉ","source new"]`) {
			t.Fatal("scoped source authority or prior provenance not retained", values)
		}
	}
	copy, err := s.Tag(ctx, tag.ID)
	if err != nil || !copy.Deleted || copy.Revision != deleted.Tag.Revision {
		t.Fatal("extraction resurrected or changed deleted identity", copy, err)
	}
	current, err := s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	requested := []string{"Café", "explicit kept"}
	if err := s.EditMetadata(ctx, p.ID, current.Revision, MetadataEdit{Tags: &requested}); !errors.Is(err, ErrConflict) {
		t.Fatal("legacy explicit assignment silently reused deleted identity", err)
	}
	restored, err := s.RestoreTagHistory(ctx, tag.ID, deleted.HistoryID, copy.Revision)
	if err != nil || restored.Tag.Deleted {
		t.Fatal(restored, err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"Café", "explicit kept"}) {
		t.Fatal("restore flattened source or lost exact explicit edges", got)
	}
}

func TestTagsLegacyPortableWithoutNewConsentRetainsPreviousArchiveSemantics(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p, _, _, _, _ := testGraph(t, s)
	editTagLabelsForTest(t, s, p.ID, []string{"private tags not approved"})
	graph, err := s.ExportPortable(ctx, PortableExportOptions{Photos: []ID{p.ID}, PayloadScope: PortableAllVersions})
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Tags) != 0 || len(graph.TagHistory) != 0 {
		t.Fatal("omitted tag consent expanded export")
	}
	graph.SchemaVersion = 23
	target, _ := testStore(t)
	if err := target.ImportPortable(ctx, graph, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal("previous-schema portable archive rejected", err)
	}
	if got := tagPhotoLabelsForTest(t, target, p.ID); len(got) != 0 {
		t.Fatal("legacy archive unexpectedly opted into tags", got)
	}
}
