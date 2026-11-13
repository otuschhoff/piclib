package faceai

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"math"
	"testing"
)

func TestInferenceInputAndVectorBounds(t *testing.T) {
	n := &Network{}
	for _, data := range [][]byte{nil, []byte("not JPEG"), make([]byte, 8<<20+1)} {
		if _, err := n.Analyze(context.Background(), Request{JPEG: data}); err == nil {
			t.Fatal("invalid preview accepted")
		}
	}
	for _, size := range []image.Point{{1351, 10}, {10, 1351}} {
		var data bytes.Buffer
		if err := jpeg.Encode(&data, image.NewRGBA(image.Rect(0, 0, size.X, size.Y)), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := n.Analyze(context.Background(), Request{JPEG: data.Bytes()}); err == nil {
			t.Fatal("pixel budget ignored")
		}
	}
	a, b := make([]float32, 128), make([]float32, 128)
	a[0] = 1
	b[1] = 1
	if v, err := Cosine(a, b); err != nil || v != 0 {
		t.Fatal(v, err)
	}
	if v, err := Cosine(a, a); err != nil || v != 1 {
		t.Fatal(v, err)
	}
	b[0] = float32(math.NaN())
	if _, err := Cosine(a, b); err == nil {
		t.Fatal("nonfinite vector accepted")
	}
	if _, err := Cosine(a, []float32{1}); err == nil {
		t.Fatal("incompatible vector accepted")
	}
}
