package imaging

import (
	"image"
	"testing"
)

func TestRawPreviewFallback(t *testing.T) {
	for _, tc := range []struct {
		name            string
		sensor, preview int
		render          bool
		edge            int
		want            bool
	}{
		{"identity remains embedded", 1, 0, true, 320, false},
		{"unknown remains embedded", 0, 0, true, 320, false},
		{"verified already upright preview", 6, 1, true, 320, false},
		{"verified rotated preview", 6, 6, true, 320, false},
		{"unknown rotated preview", 6, 0, true, 320, true},
		{"unknown mirrored preview", 2, 0, true, 320, true},
		{"unsupported sensor does not guess", 6, 0, false, 320, false},
		{"small preview needs sensor", 1, 1, true, 1280, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := RawInfo{Orientation: tc.preview, SensorOrientation: tc.sensor}
			raw.Capabilities.Render.Available = tc.render
			if got := rawPreviewFallback(raw, image.Rect(0, 0, 640, 480), tc.edge) != ""; got != tc.want {
				t.Fatal("unexpected fallback", got, tc.want)
			}
		})
	}
}
