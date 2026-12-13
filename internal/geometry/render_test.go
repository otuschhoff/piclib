package geometry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"os"
	"testing"

	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRegionsFollowActualRenderedEXIFPixels(t *testing.T) {
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	for orientation := 1; orientation <= 8; orientation++ {
		path := testutil.SyntheticJPEG(t, uint16(orientation))
		fd, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := tools.RenderFile(context.Background(), fd, 1280, false)
		if closeErr := fd.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		provenance, err := json.Marshal(preview.Provenance)
		if err != nil {
			t.Fatal(err)
		}
		frame, basis, err := geometry.PreviewBasis(string(provenance))
		if err != nil || basis != "upright_full" || frame.Orientation != orientation {
			t.Fatal("actual transform context", frame, basis, err)
		}
		rect, err := geometry.Upright(geometry.Rect{X: .05, Y: .05, W: .3, H: .3}, orientation)
		if err != nil {
			t.Fatal(err)
		}
		pixels, err := jpeg.Decode(bytes.NewReader(preview.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		x := int((rect.X + rect.W/2) * float64(frame.Width))
		y := int((rect.Y + rect.H/2) * float64(frame.Height))
		r, g, b, _ := pixels.At(x, y).RGBA()
		if r < 45000 || g > 4000 || b > 4000 {
			t.Fatalf("orientation %d: transformed source red face region overlays wrong actual pixels: %d,%d = %d,%d,%d", orientation, x, y, r, g, b)
		}
	}
	unknown := `{"width":400,"height":300,"orientation":1,"orientationKnown":true,"cropMappingKnown":false}`
	_, basis, err := geometry.PreviewBasis(unknown)
	if err != nil || basis != "representation_preview" {
		t.Fatal("guessed full-image crop", basis, err)
	}
}
