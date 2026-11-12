package geometry

import (
	"math"
	"testing"
)

func closeRect(a, b Rect) bool {
	return math.Abs(a.X-b.X) < 1e-10 && math.Abs(a.Y-b.Y) < 1e-10 && math.Abs(a.W-b.W) < 1e-10 && math.Abs(a.H-b.H) < 1e-10
}
func TestEXIFBoundaryRoundoffStaysValid(t *testing.T) {
	input := Rect{.1, .2, .9, .8}
	for orientation := 1; orientation <= 8; orientation++ {
		upright, err := Upright(input, orientation)
		if err != nil || upright.Validate() != nil {
			t.Fatal("mirror introduced a negative boundary", orientation, upright, err)
		}
		stored, err := Stored(upright, orientation)
		if err != nil || stored.Validate() != nil || !closeRect(stored, input) {
			t.Fatal("boundary inverse lost valid geometry", orientation, stored, err)
		}
	}
}

func TestAllEXIFOrientationsAndExplicitCrop(t *testing.T) {
	input := Rect{.1, .2, .3, .4}
	expected := []Rect{{.1, .2, .3, .4}, {.6, .2, .3, .4}, {.6, .4, .3, .4}, {.1, .4, .3, .4}, {.2, .1, .4, .3}, {.4, .1, .4, .3}, {.4, .6, .4, .3}, {.2, .6, .4, .3}}
	for i, want := range expected {
		got, err := Upright(input, i+1)
		if err != nil || !closeRect(got, want) {
			t.Fatalf("orientation %d: %+v != %+v: %v", i+1, got, want, err)
		}
		back, err := Stored(got, i+1)
		if err != nil || !closeRect(input, back) {
			t.Fatalf("orientation inverse %d: %+v %v", i+1, back, err)
		}
	}
	crop := Rect{.2, .1, .5, .75}
	mapped, err := FromCrop(input, &crop)
	if err != nil || !closeRect(mapped, Rect{.25, .25, .15, .3}) {
		t.Fatal(mapped, err)
	}
	if _, err := FromCrop(input, nil); err == nil {
		t.Fatal("guessed unknown crop")
	}
	if _, err := Upright(input, 0); err == nil {
		t.Fatal("guessed unknown orientation")
	}
	for _, bad := range []Rect{{-1, 0, 1, 1}, {0, 0, 0, 1}, {.8, .2, .3, .2}, {0, 0, math.NaN(), .1}, {0, math.Inf(1), .2, .3}} {
		if err := bad.Validate(); err == nil {
			t.Fatal("invalid rectangle accepted", bad)
		}
	}
}
