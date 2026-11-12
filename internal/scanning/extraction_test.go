package scanning

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"piclib/internal/catalog"
)

func TestPartialMetadataRecoversWithoutChangingSourceIdentity(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	original := s.Extract
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		info, err := original(ctx, file)
		info.Metadata = json.RawMessage("null")
		info.Warnings = []string{"embedded_metadata_failed"}
		return info, err
	}
	first := complete(t, s, root.ID, "partial-metadata-initial")
	if first.Cataloged != 1 {
		t.Fatalf("valid image not cataloged: %+v", first)
	}
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		info, err := original(ctx, file)
		info.Metadata = json.RawMessage(`{"tags":{"IFD0:Make":"recovered camera"}}`)
		return info, err
	}
	complete(t, s, root.ID, "partial-metadata-recovered")
	current, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil || current.ID != old.ID || string(current.Extraction.Metadata) == "null" {
		t.Fatalf("partial extraction stuck or identity changed: %+v %v", current, err)
	}
	representation, err := store.Representation(ctx, current.RepresentationID)
	if err != nil {
		t.Fatal(err)
	}
	subject := catalog.Subject{Photo: current.PhotoID, Version: &representation.VersionID, Representation: &representation.ID}
	value, err := store.EffectiveMetadata(ctx, subject, "exif.IFD0:Make")
	if err != nil || value.Value == nil || string(value.Value.Value) != `"recovered camera"` {
		t.Fatalf("recovered extraction absent from effective provenance: %+v %v", value, err)
	}
}
