//go:build imaging

package imaging_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/orientation"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRealORFCatalogRotationAndOrientationCommit(t *testing.T) {
	ctx := context.Background()
	tools := tools(t)
	original := testutil.NativeFixture(t, "olympus-em5.orf")
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(original)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	catalogPreview, err := tools.RenderFile(imaging.WithOrientation(ctx, 6), file, 512, false)
	if err != nil {
		t.Fatal(err)
	}
	if catalogPreview.Provenance.CatalogOrientation != 6 || catalogPreview.Provenance.Method != "decoded" || catalogPreview.Provenance.Height != 512 || catalogPreview.Provenance.Width >= 512 {
		t.Fatal("RAW override guessed embedded preview orientation", catalogPreview.Provenance)
	}
	path := filepath.Join(t.TempDir(), "orientation-only.orf")
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	report, rewriteErr := orientation.Rewrite(ctx, file, int64(len(before)), output, "orf", 6)
	if closeErr := output.Close(); rewriteErr != nil || closeErr != nil {
		t.Fatal(rewriteErr, closeErr)
	}
	hash := sha256.Sum256(before)
	if report.InputHash != hex.EncodeToString(hash[:]) || report.After != 6 || report.OutputBytes != report.InputBytes {
		t.Fatal("real ORF preservation report", report)
	}
	after, err := os.ReadFile(path)
	if err != nil || len(before) != len(after) {
		t.Fatal("RAW byte length changed", err)
	}
	differences := 0
	for index := range before {
		if before[index] != after[index] {
			differences++
		}
	}
	if differences < 1 || differences > 2 {
		t.Fatalf("orientation-only ORF commit changed %d bytes, including non-orientation data", differences)
	}
	committedFile, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer committedFile.Close()
	info, err := tools.ReadFileInfo(ctx, committedFile)
	if err != nil || info.MetadataError != "" || info.Metadata.Orientation != 6 || info.Raw == nil || info.Raw.SensorOrientation != 6 {
		t.Fatal("native decoder did not observe the committed orientation", info, err)
	}
	committed, err := tools.Render(imaging.WithOrientation(ctx, 6), path, 512, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed.JPEG, catalogPreview.JPEG) {
		t.Fatal("file commit changed sensor rendering or applied the rotation twice")
	}
	unchanged, err := os.ReadFile(original)
	if err != nil || !bytes.Equal(before, unchanged) {
		t.Fatal("fixture/original modified by catalog rendering or file rewrite", err)
	}
}
