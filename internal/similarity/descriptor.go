// Package similarity describes already orientation-normalized rendered pixels.
// Its suggestions are review evidence, never proof that files can be removed.
package similarity

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"math/bits"
)

const (
	Recipe       = "rgb24-area-dhash64-v2"
	Grid         = 24
	EncodedSize  = 16 + Grid*Grid*3
	MaxJPEGBytes = 2 << 20
	MaxPixels    = 320 * 320
)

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
	// Fractional area integration keeps the recipe stable across resizes and
	// avoids nearest-neighbor aliasing, even for images smaller than the grid.
	sample := func(gw, gh int, output []float64) error {
		for gy := 0; gy < gh; gy++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			y0, y1 := float64(gy*b.Dy())/float64(gh), float64((gy+1)*b.Dy())/float64(gh)
			for gx := 0; gx < gw; gx++ {
				x0, x1 := float64(gx*b.Dx())/float64(gw), float64((gx+1)*b.Dx())/float64(gw)
				var rgb [3]float64
				for y := int(y0); y < int(math.Ceil(y1)); y++ {
					wy := math.Min(float64(y+1), y1) - math.Max(float64(y), y0)
					for x := int(x0); x < int(math.Ceil(x1)); x++ {
						weight := wy * (math.Min(float64(x+1), x1) - math.Max(float64(x), x0))
						r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
						rgb[0] += float64(r>>8) * weight
						rgb[1] += float64(g>>8) * weight
						rgb[2] += float64(bl>>8) * weight
					}
				}
				for c := range rgb {
					output[(gy*gw+gx)*3+c] = rgb[c] / ((x1 - x0) * (y1 - y0))
				}
			}
		}
		return nil
	}
	grid := make([]float64, len(d.RGB))
	if err := sample(Grid, Grid, grid); err != nil {
		return Descriptor{}, err
	}
	for i, v := range grid {
		d.RGB[i] = byte(math.Round(v))
	}
	hashGrid := make([]float64, 9*8*3)
	if err := sample(9, 8, hashGrid); err != nil {
		return Descriptor{}, err
	}
	luma := func(i int) float64 { return .299*hashGrid[i*3] + .587*hashGrid[i*3+1] + .114*hashGrid[i*3+2] }
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if luma(y*9+x) > luma(y*9+x+1) {
				d.Hash |= uint64(1) << uint(y*8+x)
			}
		}
	}
	return d, nil
}

func (d Descriptor) Bands() [8]byte {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], d.Hash)
	return b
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
