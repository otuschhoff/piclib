package imaging

import (
	"context"
	"image"
	"image/color"
	"testing"
)

func TestAllOrientations(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	for i := 0; i < 6; i++ {
		source.SetNRGBA(i%2, i/2, color.NRGBA{R: uint8(i + 1), A: 255})
	}
	expected := []string{"123456", "214365", "654321", "563412", "135246", "531642", "642531", "246135"}
	for orientation, want := range expected {
		got, err := orient(context.Background(), source, orientation+1)
		if err != nil {
			t.Fatal(err)
		}
		var actual []byte
		for y := 0; y < got.Bounds().Dy(); y++ {
			for x := 0; x < got.Bounds().Dx(); x++ {
				r, _, _, _ := got.At(x, y).RGBA()
				actual = append(actual, byte(r>>8)+'0')
			}
		}
		if string(actual) != want {
			t.Errorf("orientation %d: %s != %s", orientation+1, actual, want)
		}
	}
	if _, err := orient(context.Background(), source, 0); err == nil {
		t.Fatal("invalid orientation accepted")
	}
}

func TestProtocolPixelBounds(t *testing.T) {
	for _, info := range []NativeInfo{
		{Kind: "rgb8", Width: 1, Height: 1},
		{Kind: "rgb8", Width: MaxPixels, Height: 1},
		{Kind: "jpeg"}, {Kind: "unknown"},
	} {
		if _, err := nativePixels(info, nil); err == nil {
			t.Fatalf("accepted invalid worker layout %+v", info)
		}
	}
	if validDimensions(65535, 65535) || validDimensions(-1, 2) {
		t.Fatal("pixel limit not enforced")
	}
}
