// Package similarity describes already orientation-normalized rendered pixels.
// Its suggestions are review evidence, never proof that files can be removed.
package similarity

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/bits"
	"sync"
)

const (
	Recipe       = "rgb24-area-dhash64-v2"
	Grid         = 24
	rgbChannels  = 3
	hashGridW    = 9
	hashGridH    = 8
	EncodedSize  = 16 + Grid*Grid*rgbChannels
	MaxJPEGBytes = 2 << 20
	MaxPixels    = 320 * 320
)

var rgbScratchPool = sync.Pool{
	New: func() any {
		buf := make([]byte, MaxPixels*rgbChannels)
		return &buf
	},
}

type Descriptor struct {
	Width, Height uint32
	Hash          uint64
	RGB           [Grid * Grid * 3]byte
}

// FromJPEG accepts only the bounded, normalized thumbnail output, not originals.
func FromJPEG(ctx context.Context, data []byte) (Descriptor, error) {
	if err := ctx.Err(); err != nil {
		return Descriptor{}, err
	}
	if len(data) == 0 || len(data) > MaxJPEGBytes {
		return Descriptor{}, errors.New("similarity: thumbnail size exceeds limit")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Descriptor{}, err
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 320 || config.Height > 320 || config.Width*config.Height > MaxPixels {
		return Descriptor{}, errors.New("similarity: thumbnail dimensions exceed limit")
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return Descriptor{}, err
	}
	return FromImage(ctx, img)
}

// FromImage must receive pixels after EXIF/RAW orientation normalization.
func FromImage(ctx context.Context, img image.Image) (Descriptor, error) {
	if img == nil {
		return Descriptor{}, errors.New("similarity: normalized image is nil")
	}
	b := img.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > 320 || b.Dy() > 320 {
		return Descriptor{}, errors.New("similarity: normalized image must be at most 320 pixels per edge")
	}
	d := Descriptor{Width: uint32(b.Dx()), Height: uint32(b.Dy())}
	// Pre-extract 8-bit RGB once using a pooled buffer and direct pixel slices
	// so area integration avoids per-pixel interface calls and heap churn.
	w, h := b.Dx(), b.Dy()
	pooled, _ := rgbScratchPool.Get().(*[]byte)
	if pooled == nil {
		buf := make([]byte, MaxPixels*rgbChannels)
		pooled = &buf
	}
	defer rgbScratchPool.Put(pooled)
	srcRGB := (*pooled)[:w*h*rgbChannels]
	extractRGB(img, b, w, h, srcRGB)
	// Fractional area integration keeps the recipe stable across resizes and
	// avoids nearest-neighbor aliasing, even for images smaller than the grid.
	sample := func(gw, gh int, output []float64) error {
		for gy := range gh {
			if err := ctx.Err(); err != nil {
				return err
			}
			y0, y1 := float64(gy*h)/float64(gh), float64((gy+1)*h)/float64(gh)
			for gx := range gw {
				x0, x1 := float64(gx*w)/float64(gw), float64((gx+1)*w)/float64(gw)
				var rgb [rgbChannels]float64
				for y := int(y0); y < int(math.Ceil(y1)); y++ {
					wy := math.Min(float64(y+1), y1) - math.Max(float64(y), y0)
					row := y * w * rgbChannels
					for x := int(x0); x < int(math.Ceil(x1)); x++ {
						weight := wy * (math.Min(float64(x+1), x1) - math.Max(float64(x), x0))
						off := row + x*rgbChannels
						rgb[0] += float64(srcRGB[off]) * weight
						rgb[1] += float64(srcRGB[off+1]) * weight
						rgb[2] += float64(srcRGB[off+2]) * weight
					}
				}
				inv := 1.0 / ((x1 - x0) * (y1 - y0))
				for c := range rgb {
					output[(gy*gw+gx)*rgbChannels+c] = rgb[c] * inv
				}
			}
		}
		return nil
	}
	var grid [Grid * Grid * rgbChannels]float64
	if err := sample(Grid, Grid, grid[:]); err != nil {
		return Descriptor{}, err
	}
	for i, v := range grid {
		d.RGB[i] = byte(math.Round(v))
	}
	var hashGrid [hashGridW * hashGridH * rgbChannels]float64
	if err := sample(hashGridW, hashGridH, hashGrid[:]); err != nil {
		return Descriptor{}, err
	}
	luma := func(i int) float64 {
		return .299*hashGrid[i*rgbChannels] + .587*hashGrid[i*rgbChannels+1] + .114*hashGrid[i*rgbChannels+2]
	}
	for y := range hashGridH {
		for x := range hashGridH {
			if luma(y*hashGridW+x) > luma(y*hashGridW+x+1) {
				d.Hash |= uint64(1) << uint(y*hashGridH+x)
			}
		}
	}
	return d, nil
}

func extractRGB(img image.Image, b image.Rectangle, w, h int, dstRGB []byte) {
	switch im := img.(type) {
	case *image.RGBA:
		for y := range h {
			row := im.Pix[(b.Min.Y+y-im.Rect.Min.Y)*im.Stride:]
			dst := y * w * rgbChannels
			for x := range w {
				off := (b.Min.X + x - im.Rect.Min.X) * 4
				dstRGB[dst+x*rgbChannels] = row[off]
				dstRGB[dst+x*rgbChannels+1] = row[off+1]
				dstRGB[dst+x*rgbChannels+2] = row[off+2]
			}
		}
	case *image.NRGBA:
		for y := range h {
			row := im.Pix[(b.Min.Y+y-im.Rect.Min.Y)*im.Stride:]
			dst := y * w * rgbChannels
			for x := range w {
				off := (b.Min.X + x - im.Rect.Min.X) * 4
				a := uint32(row[off+3])
				dstRGB[dst+x*rgbChannels] = uint8((uint32(row[off]) * a / 0xff) & 0xff)
				dstRGB[dst+x*rgbChannels+1] = uint8((uint32(row[off+1]) * a / 0xff) & 0xff)
				dstRGB[dst+x*rgbChannels+2] = uint8((uint32(row[off+2]) * a / 0xff) & 0xff)
			}
		}
	case *image.YCbCr:
		for y := range h {
			py := b.Min.Y + y
			dst := y * w * rgbChannels
			for x := range w {
				px := b.Min.X + x
				yi := im.YOffset(px, py)
				ci := im.COffset(px, py)
				r, g, bl := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
				dstRGB[dst+x*rgbChannels] = r
				dstRGB[dst+x*rgbChannels+1] = g
				dstRGB[dst+x*rgbChannels+2] = bl
			}
		}
	default:
		for y := range h {
			dst := y * w * rgbChannels
			for x := range w {
				r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				dstRGB[dst+x*rgbChannels] = uint8((r >> 8) & 0xff)
				dstRGB[dst+x*rgbChannels+1] = uint8((g >> 8) & 0xff)
				dstRGB[dst+x*rgbChannels+2] = uint8((bl >> 8) & 0xff)
			}
		}
	}
}

func (d Descriptor) Bands() [8]byte {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], d.Hash)
	return b
}

// BandsNear partitions the 64-bit dHash into 5 disjoint bands (13+13+13+13+12
// bits). By the pigeonhole principle, any two hashes with Hamming distance <= 4
// share at least one band while shrinking average bucket sizes 32x vs 8-bit bands.
func (d Descriptor) BandsNear() [5]uint16 {
	return [5]uint16{
		uint16(d.Hash & 0x1fff),
		uint16((d.Hash >> 13) & 0x1fff),
		uint16((d.Hash >> 26) & 0x1fff),
		uint16((d.Hash >> 39) & 0x1fff),
		uint16((d.Hash >> 52) & 0x0fff),
	}
}

func (d Descriptor) Encode() []byte {
	data := make([]byte, EncodedSize)
	binary.LittleEndian.PutUint32(data, d.Width)
	binary.LittleEndian.PutUint32(data[4:], d.Height)
	binary.LittleEndian.PutUint64(data[8:], d.Hash)
	copy(data[16:], d.RGB[:])
	return data
}

func Decode(data []byte) (Descriptor, error) {
	if len(data) != EncodedSize {
		return Descriptor{}, errors.New("similarity: invalid descriptor length")
	}
	d := Descriptor{Width: binary.LittleEndian.Uint32(data), Height: binary.LittleEndian.Uint32(data[4:]), Hash: binary.LittleEndian.Uint64(data[8:])}
	if d.Width == 0 || d.Height == 0 || d.Width > 320 || d.Height > 320 {
		return Descriptor{}, errors.New("similarity: invalid descriptor dimensions")
	}
	copy(d.RGB[:], data[16:])
	return d, nil
}

type Match struct {
	Kind           string  `json:"kind"`
	HashDistance   int     `json:"hashDistance"`
	PixelDistance  float64 `json:"pixelDistance"`
	AspectDistance float64 `json:"aspectDistance"`
}

func Compare(a, b Descriptor) Match {
	m := Match{Kind: "different", HashDistance: bits.OnesCount64(a.Hash ^ b.Hash)}
	for i, v := range a.RGB {
		m.PixelDistance += math.Abs(float64(v) - float64(b.RGB[i]))
	}
	m.PixelDistance /= float64(len(a.RGB)) * 255
	ar, br := float64(a.Width)/float64(a.Height), float64(b.Width)/float64(b.Height)
	m.AspectDistance = math.Abs(ar-br) / math.Max(ar, br)
	if m.NearIdentical() && (a.Width != b.Width || a.Height != b.Height) {
		m.Kind = "resized_recompressed"
	} else if m.AspectDistance <= .08 && m.HashDistance <= 18 && m.PixelDistance <= .16 {
		m.Kind = "similar"
	}
	return m
}

func (m Match) NearIdentical() bool {
	return m.AspectDistance <= .015 && m.HashDistance <= 4 && m.PixelDistance <= .018
}

// ConfidencePercent returns a 0..100 visual similarity percentage derived
// directly from normalized 24x24 RGB pixel distance (60% weight) and 64-bit
// dHash Hamming distance (40% weight). It is review evidence, not identity proof.
func (m Match) ConfidencePercent() int {
	pixelScore := math.Max(0, 1-m.PixelDistance)
	hashScore := math.Max(0, 1-float64(m.HashDistance)/64.0)
	pct := int(math.Round((0.6*pixelScore + 0.4*hashScore) * 100))
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}
