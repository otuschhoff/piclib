package scanning

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestScanAutomaticallyAssociatesOnlyProvenPairsAndRetainsUnpair(t *testing.T) {
	s, store, _, root, path := setup(t)
	s.Extract = func(_ context.Context, file *os.File) (catalog.Extraction, error) {
		format := "jpeg"
		if strings.HasSuffix(file.Name(), ".orf") {
			format = "orf"
		}
		metadata := json.RawMessage(`{"tags":{"IFD0:Make":"OLYMPUS","IFD0:Model":"E-M1","IFD0/Exif:DateTimeOriginal":"2020:01:02 03:04:05","IFD0/Exif:SubSecTimeOriginal":"123"}}`)
		if strings.Contains(file.Name(), "uncertain") {
			metadata = json.RawMessage(`{"tags":{}}`)
		}
		return catalog.Extraction{Format: format, Width: 4000, Height: 3000, Metadata: metadata}, nil
	}
	for _, name := range []string{"proven.orf", "proven.jpg", "uncertain.orf", "uncertain.jpg"} {
		photo(t, filepath.Join(path, name))
	}
	run := complete(t, s, root.ID, "pair-evidence")
	if run.State != "completed" || run.Cataloged != 4 {
		t.Fatalf("scan: %+v", run)
	}
	ctx := context.Background()
	raw, err := store.ObservedPath(ctx, root.ID, "proven.orf")
	if err != nil {
		t.Fatal(err)
	}
	jpeg, err := store.ObservedPath(ctx, root.ID, "proven.jpg")
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := store.PairsByPhoto(ctx, raw.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 1 || pairs[0].Source != "automatic" || pairs[0].JPEG.FileID != jpeg.ID || raw.PhotoID == jpeg.PhotoID {
		t.Fatalf("automatic association: %+v", pairs)
	}
	uncertain, err := store.ObservedPath(ctx, root.ID, "uncertain.orf")
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := store.PairsByPhoto(ctx, uncertain.PhotoID)
	if err != nil || len(rejected) != 0 {
		t.Fatalf("insufficient evidence paired: %+v %v", rejected, err)
	}
	if err := store.Unpair(ctx, pairs[0].ID, pairs[0].Revision); err != nil {
		t.Fatal(err)
	}
	run = complete(t, s, root.ID, "pair-recheck")
	if run.Unchanged != 4 || run.State != "completed" {
		t.Fatalf("recheck: %+v", run)
	}
	pairs, err = store.PairsByPhoto(ctx, raw.PhotoID)
	if err != nil || len(pairs) != 0 {
		t.Fatalf("explicit unpair not retained: %+v %v", pairs, err)
	}
}
