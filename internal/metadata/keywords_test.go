package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"slices"
	"testing"

	"github.com/otuschhoff/piclib/internal/metasync"
)

func TestReaderPreservesStandardXMPKeywordsWithoutWritingOriginal(t *testing.T) {
	ctx := context.Background()
	var raster, output bytes.Buffer
	if err := jpeg.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12, 8)), nil); err != nil {
		t.Fatal(err)
	}
	tags := []string{"Cafe\u0301", "STRASSE", "Straße", "flat / label"}
	if _, err := metasync.RewriteJPEG(ctx, bytes.NewReader(raster.Bytes()), &output, metasync.Metadata{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	file := sourceFile(t, output.Bytes())
	beforeInfo, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	result, err := (Reader{}).ReadFile(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	var actual []string
	if err := json.Unmarshal(result.Tags["XMP:Subject"], &actual); err != nil || !slices.Equal(actual, tags) {
		t.Fatal("source spellings were normalized or lost at extraction", actual, err)
	}
	after, err := os.ReadFile(file.Name())
	if err != nil || !bytes.Equal(after, output.Bytes()) {
		t.Fatal("metadata reader wrote original", err)
	}
	afterInfo, err := file.Stat()
	if err != nil || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("metadata reader touched original", err)
	}
}
