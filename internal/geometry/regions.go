package geometry

import (
	"encoding/json"
	"fmt"
	"math"
)

type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}
type Preview struct {
	Width            int  `json:"width"`
	Height           int  `json:"height"`
	Orientation      int  `json:"orientation"`
	OrientationKnown bool `json:"orientationKnown"`
	CropMappingKnown bool `json:"cropMappingKnown"`
}

func PreviewBasis(provenance string) (Preview, string, error) {
	var p Preview
	if err := json.Unmarshal([]byte(provenance), &p); err != nil {
		return p, "", fmt.Errorf("invalid stored preview provenance")
	}
	if p.Width < 1 || p.Height < 1 || p.Width > 1280 || p.Height > 1280 || (p.OrientationKnown && (p.Orientation < 1 || p.Orientation > 8)) {
		return p, "", fmt.Errorf("invalid preview dimensions or orientation")
	}
	basis := "representation_preview"
	if p.OrientationKnown && p.CropMappingKnown {
		basis = "upright_full"
	}
	return p, basis, nil
}

func (r Rect) Validate() error {
	for _, v := range []float64{r.X, r.Y, r.W, r.H} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("region coordinates must be finite")
		}
	}
	if r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > 1+1e-9 || r.Y+r.H > 1+1e-9 {
		return fmt.Errorf("region must be nonempty and inside the image")
	}
	return nil
}

// Upright maps stored-pixel coordinates through an EXIF orientation.
func Upright(r Rect, orientation int) (Rect, error) {
	if err := r.Validate(); err != nil {
		return Rect{}, err
	}
	right, bottom := math.Max(0, 1-(r.X+r.W)), math.Max(0, 1-(r.Y+r.H))
	switch orientation {
	case 1:
		return r, nil
	case 2:
		return Rect{right, r.Y, r.W, r.H}, nil
	case 3:
		return Rect{right, bottom, r.W, r.H}, nil
	case 4:
		return Rect{r.X, bottom, r.W, r.H}, nil
	case 5:
		return Rect{r.Y, r.X, r.H, r.W}, nil
	case 6:
		return Rect{bottom, r.X, r.H, r.W}, nil
	case 7:
		return Rect{bottom, right, r.H, r.W}, nil
	case 8:
		return Rect{r.Y, right, r.H, r.W}, nil
	default:
		return Rect{}, fmt.Errorf("unknown EXIF orientation")
	}
}

func Stored(r Rect, orientation int) (Rect, error) {
	if orientation == 6 {
		return Upright(r, 8)
	}
	if orientation == 8 {
		return Upright(r, 6)
	}
	return Upright(r, orientation)
}

// FromCrop requires an explicit crop in upright full-image space. Unknown RAW
// preview crops are not an identity mapping.
func FromCrop(region Rect, crop *Rect) (Rect, error) {
	if err := region.Validate(); err != nil {
		return Rect{}, err
	}
	if crop == nil {
		return Rect{}, fmt.Errorf("full-image crop mapping is unknown")
	}
	if err := crop.Validate(); err != nil {
		return Rect{}, err
	}
	return Rect{crop.X + region.X*crop.W, crop.Y + region.Y*crop.H, region.W * crop.W, region.H * crop.H}, nil
}
