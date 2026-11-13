package catalog

import (
	"context"
	"encoding/json"
	"testing"
)

func TestFileMetadataUsesChosenVersionNotPreferredVersion(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	photo, preferred, first, root, firstFile := testGraph(t, store)
	second, err := store.AddVersion(ctx, photo.ID, livePhoto(t, store, photo.ID).Revision, 2, "Other edition")
	if err != nil {
		t.Fatal(err)
	}
	representation, err := store.AddRepresentation(ctx, second.ID, second.Revision, Representation{Role: "rendered", Format: "jpeg", Width: 512, Height: 384})
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.AddFile(ctx, representation.ID, representation.Revision, FileInstance{RootID: root.ID, RelativePath: "other.jpg", Status: "present"})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []Metadata{
		{Subject: Subject{Photo: photo.ID, Version: &preferred.ID, Representation: &first.ID}, Field: "rating", Value: json.RawMessage(`2`), SourceKind: "user", SourceRef: "first-edition", SourceRevision: "1", Accepted: true},
		{Subject: Subject{Photo: photo.ID, Version: &second.ID, Representation: &representation.ID}, Field: "rating", Value: json.RawMessage(`5`), SourceKind: "user", SourceRef: "second-edition", SourceRevision: "1", Accepted: true},
	} {
		if _, err := store.PutMetadata(ctx, livePhoto(t, store, photo.ID).Revision, input); err != nil {
			t.Fatal(err)
		}
	}
	rating := func(view MetadataView) string {
		t.Helper()
		for _, field := range view.Fields {
			if field.Name == "rating" && field.Selection.Value != nil {
				return string(field.Selection.Value.Value)
			}
		}
		t.Fatal("rating was lost from scoped metadata")
		return ""
	}
	view, err := store.FileMetadata(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rating(view) != "5" {
		t.Fatal("selected physical edition used preferred edition metadata", rating(view))
	}
	view, err = store.FileMetadata(ctx, firstFile.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rating(view) != "2" {
		t.Fatal("original physical edition changed", rating(view))
	}
	view, err = store.PhotoMetadata(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rating(view) != "2" {
		t.Fatal("file-scoped query changed existing preferred-photo behavior", rating(view))
	}
}
