package similarity

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"golang.org/x/image/draw"
)

func synthetic() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 288, 192))
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			c := color.NRGBA{uint8(20 + x*190/288), uint8(30 + y*180/192), uint8(80 + (x+y)*100/480), 255}
			if (x-90)*(x-90)+(y-90)*(y-90) < 38*38 {
				c = color.NRGBA{220, 30, 70, 255}
			}
			if x > 180 && x < 240 && y > 30 && y < 145 {
				c = color.NRGBA{35, 175, 65, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func encoded(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestDescriptorJPEGTransformsAndBurst(t *testing.T) {
	ctx := context.Background()
	img := synthetic()
	a, err := FromJPEG(ctx, encoded(t, img, 95))
	if err != nil {
		t.Fatal(err)
	}
	small := image.NewNRGBA(image.Rect(0, 0, 144, 96))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	b, err := FromJPEG(ctx, encoded(t, small, 65))
	if err != nil {
		t.Fatal(err)
	}
	m := Compare(a, b)
	if m.Kind != "resized_recompressed" {
		t.Fatalf("transformed JPEG: %+v", m)
	}
	shared := false
	for i, band := range a.Bands() {
		if b.Bands()[i] == band {
			shared = true
		}
	}
	if !shared {
		t.Fatal("transformed JPEG has no candidate band")
	}
	recompressed, err := FromJPEG(ctx, encoded(t, img, 65))
	if err != nil {
		t.Fatal(err)
	}
	if got := Compare(a, recompressed); got.Kind != "similar" || !got.NearIdentical() {
		t.Fatalf("same-size recompression must remain ambiguous: %+v", got)
	}
	burst := synthetic()
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			c := burst.NRGBAAt(x, y)
			if c.R <= 230 {
				c.R += 20
			}
			burst.SetNRGBA(x, y, c)
		}
	}
	c, err := FromJPEG(ctx, encoded(t, burst, 90))
	if err != nil {
		t.Fatal(err)
	}
	if got := Compare(a, c); got.Kind != "similar" {
		t.Fatalf("burst must remain merely similar: %+v", got)
	}
	different := image.NewNRGBA(img.Bounds())
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			different.SetNRGBA(x, y, color.NRGBA{15, 20, 245, 255})
		}
	}
	d, err := FromJPEG(ctx, encoded(t, different, 90))
	if err != nil {
		t.Fatal(err)
	}
	if got := Compare(a, d); got.Kind != "different" {
		t.Fatalf("unrelated pixels: %+v", got)
	}
	round, err := Decode(a.Encode())
	if err != nil || round != a {
		t.Fatalf("codec changed descriptor: %v", err)
	}
	if got := (Match{HashDistance: 0, PixelDistance: 0}).ConfidencePercent(); got != 100 {
		t.Fatalf("identical confidence = %d, want 100", got)
	}
	if got := m.ConfidencePercent(); got < 95 || got > 100 {
		t.Fatalf("resized/recompressed confidence = %d, want 95..100", got)
	}
	if got := Compare(a, d).ConfidencePercent(); got >= 90 {
		t.Fatalf("unrelated image confidence = %d, want < 90", got)
	}
}

func TestDescriptorBoundsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FromImage(ctx, synthetic()); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
	if _, err := FromJPEG(ctx, []byte("bad")); err != context.Canceled {
		t.Fatalf("JPEG cancellation: %v", err)
	}
	for _, img := range []image.Image{image.NewRGBA(image.Rect(0, 0, 321, 1)), image.NewRGBA(image.Rectangle{})} {
		if _, err := FromImage(context.Background(), img); err == nil {
			t.Fatal("over-budget dimensions accepted")
		}
	}
	if _, err := FromJPEG(context.Background(), make([]byte, MaxJPEGBytes+1)); err == nil {
		t.Fatal("over-budget JPEG accepted")
	}
	if _, err := FromJPEG(context.Background(), []byte("not JPEG")); err == nil {
		t.Fatal("invalid JPEG accepted")
	}
	if _, err := Decode(make([]byte, EncodedSize)); err == nil {
		t.Fatal("zero dimensions accepted")
	}
}

type genericImage struct{ image.Image }

func TestFromImageFastPathsBitExactAndBandsNearRecall(t *testing.T) {
	ctx := context.Background()
	nrgba := synthetic()
	rgba := image.NewRGBA(nrgba.Bounds())
	draw.Copy(rgba, rgba.Bounds().Min, nrgba, nrgba.Bounds(), draw.Src, nil)
	ycbcr, err := jpeg.Decode(bytes.NewReader(encoded(t, nrgba, 90)))
	if err != nil {
		t.Fatal(err)
	}
	for name, img := range map[string]image.Image{"nrgba": nrgba, "rgba": rgba, "ycbcr": ycbcr} {
		fast, err := FromImage(ctx, img)
		if err != nil {
			t.Fatal(name, err)
		}
		slow, err := FromImage(ctx, genericImage{img})
		if err != nil {
			t.Fatal(name, err)
		}
		if fast != slow {
			t.Fatalf("%s fast-path diverged from generic At(): hash %x vs %x", name, fast.Hash, slow.Hash)
		}
	}

	// Pigeonhole guarantee: any 4-bit perturbation of a 64-bit hash must share
	// at least one of the 5 disjoint BandsNear() buckets.
	base := Descriptor{Hash: 0x0123456789abcdef}
	bb := base.BandsNear()
	for _, mask := range []uint64{
		1 << 0,
		(1 << 0) | (1 << 13),
		(1 << 0) | (1 << 13) | (1 << 26),
		(1 << 0) | (1 << 13) | (1 << 26) | (1 << 39),
		(1 << 5) | (1 << 18) | (1 << 31) | (1 << 55),
	} {
		other := Descriptor{Hash: base.Hash ^ mask}
		ob := other.BandsNear()
		matched := false
		for i := range bb {
			if bb[i] == ob[i] {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("BandsNear missed Hamming<=4 mask %016x", mask)
		}
	}
	if _, err := Decode([]byte{1}); err == nil {
		t.Fatal("short descriptor accepted")
	}
	small := image.NewNRGBA(image.Rect(2, 3, 3, 4))
	small.SetNRGBA(2, 3, color.NRGBA{80, 100, 120, 255})
	d, err := FromImage(context.Background(), small)
	if err != nil {
		t.Fatal(err)
	}
	if d.RGB[0] != 80 || d.RGB[1] != 100 || d.RGB[2] != 120 {
		t.Fatalf("small-image area integration: %v", d.RGB[:3])
	}
}
