package metadata_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestJPEGMetadataInProcess(t *testing.T) {
	for orientation := uint16(1); orientation <= 8; orientation++ {
		path := testutil.SyntheticJPEG(t, orientation)
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		renamed := path + ".renamed"
		if err := os.Rename(path, renamed); err != nil {
			t.Fatal(err)
		}
		result, err := (metadata.Reader{}).ReadFile(context.Background(), file)
		if err != nil || result.Tool != metadata.GoExifModule ||
			result.ToolVersion != metadata.GoExifVersion || result.Orientation != int(orientation) || !result.Present {
			t.Fatalf("EXIF result: %+v, %v", result, err)
		}
		if err := testutil.VerifySHA256(renamed, fmt.Sprintf("%x", sha256.Sum256(before))); err != nil {
			t.Fatal(err)
		}
	}
}
