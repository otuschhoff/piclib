package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
)

func TestExtractionRetainsHistoryButDoesNotKeepRemovedTagsCurrent(t *testing.T) {
	store, _ := testStore(t)
	photo, version, representation, _, file := testGraph(t, store)
	ctx := context.Background()
	subject := Subject{Photo: photo.ID, Version: &version.ID, Representation: &representation.ID}
	for _, x := range []struct {
		revision string
		data     string
	}{{"first", `{"tags":{"IFD0:Make":"synthetic"}}`}, {"second", `{"tags":{}}`}} {
		if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return putExtraction(ctx, tx, file.ID, photo.ID, version.ID, representation.ID, x.revision, Extraction{Metadata: json.RawMessage(x.data)})
		}); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := store.EffectiveMetadata(ctx, subject, "exif.IFD0:Make")
	if !errors.Is(err, ErrNotFound) || selected.Value != nil {
		t.Fatalf("removed tag still current: %+v %v", selected, err)
	}
	history, err := store.MetadataValues(ctx, subject, "exif.IFD0:Make")
	if err != nil || len(history) != 1 || history[0].SourceRevision != "first" {
		t.Fatalf("history lost: %+v %v", history, err)
	}
}
