package metasync

import (
	"errors"
	"fmt"
	"math"
)

const (
	MaxXMPBytes  = 4 << 20
	MaxXMLDepth  = 64
	MaxXMLTokens = 100000
	// Matches source.MaxBytes without taking a platform-specific dependency.
	MaxJPEGBytes int64 = 8 << 30
	// NamespacePiclib contains stable provenance IDs only, never face data.
	NamespacePiclib = "https://piclib.app/ns/1.0/"
)

var (
	ErrUnsupported = errors.New("unsupported metadata representation")
	ErrLimit       = errors.New("metadata container limit exceeded")
)

type Field string

const (
	FieldDescription Field = "description"
	FieldRating      Field = "rating"
	FieldTags        Field = "tags"
	FieldDate        Field = "date"
	FieldLocation    Field = "location"
	FieldProvenance  Field = "provenance"
)

// Metadata is a patch: nil pointers leave properties untouched; non-nil
// pointers set values, including empty strings and an empty tag list. Clear
// removes properties entirely and cannot be combined with a value for that field.
// ParseXMP returns nil pointers for absent properties.
type Metadata struct {
	Description *string     `json:"description,omitempty"`
	Rating      *int        `json:"rating,omitempty"`
	Tags        *[]string   `json:"tags,omitempty"`
	Date        *string     `json:"date,omitempty"`
	Location    *Location   `json:"location,omitempty"`
	Provenance  *Provenance `json:"provenance,omitempty"`
	Clear       []Field     `json:"clear,omitempty"`
}

// Provenance is a complete replacement for the four optional stable IDs.
// Empty strings remove individual IDs; nil Metadata.Provenance leaves all IDs
// untouched. Values are opaque ASCII identifiers, not paths or XML.
type Provenance struct {
	LibraryID        string `json:"libraryID,omitempty"`
	PhotoID          string `json:"photoID,omitempty"`
	VersionID        string `json:"versionID,omitempty"`
	RepresentationID string `json:"representationID,omitempty"`
}

// Location is in decimal degrees. The adapter owns only exif:GPSLatitude and
// exif:GPSLongitude; altitude and other GPS properties remain untouched.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func (m Metadata) validate() error {
	present := map[Field]bool{
		FieldDescription: m.Description != nil, FieldRating: m.Rating != nil,
		FieldTags: m.Tags != nil, FieldDate: m.Date != nil, FieldLocation: m.Location != nil,
		FieldProvenance: m.Provenance != nil,
	}
	seen := map[Field]bool{}
	for _, f := range m.Clear {
		p, ok := present[f]
		if !ok || p || seen[f] {
			return fmt.Errorf("invalid or conflicting clear field %q", f)
		}
		seen[f] = true
	}
	if m.Rating != nil && (*m.Rating < -1 || *m.Rating > 5) {
		return errors.New("rating must be -1 through 5")
	}
	if m.Location != nil {
		l := m.Location
		if math.IsNaN(l.Latitude) || math.IsInf(l.Latitude, 0) || math.Abs(l.Latitude) > 90 ||
			math.IsNaN(l.Longitude) || math.IsInf(l.Longitude, 0) || math.Abs(l.Longitude) > 180 {
			return errors.New("invalid geographic coordinates")
		}
	}
	size := 0
	for _, s := range []*string{m.Description, m.Date} {
		if s != nil {
			size += len(*s)
			if size > MaxXMPBytes {
				return ErrLimit
			}
		}
	}
	if m.Tags != nil {
		for _, s := range *m.Tags {
			size += len(s) + 64
			if size > MaxXMPBytes {
				return ErrLimit
			}
		}
	}
	if m.Provenance != nil {
		p := m.Provenance
		for _, s := range []string{p.LibraryID, p.PhotoID, p.VersionID, p.RepresentationID} {
			if len(s) > 128 {
				return errors.New("provenance ID exceeds 128 bytes")
			}
			for _, r := range s {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
					return errors.New("provenance ID contains invalid characters")
				}
			}
		}
	}
	return nil
}

func (m Metadata) hasValues() bool {
	return m.Description != nil || m.Rating != nil || m.Tags != nil || m.Date != nil || m.Location != nil || m.Provenance != nil
}
