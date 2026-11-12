package catalog

import (
	"encoding/json"
	"testing"
)

func TestEmbeddedCaptureDatePreservesOffsetAndFractions(t *testing.T) {
	tags := map[string]json.RawMessage{
		"IFD0/Exif:DateTimeOriginal":   json.RawMessage(`"2020:01:02 03:04:05"`),
		"IFD0/Exif:SubSecTimeOriginal": json.RawMessage(`"123456"`),
		"IFD0/Exif:OffsetTimeOriginal": json.RawMessage(`"+05:30"`),
	}

	date, ok := exifCaptureDate(tags)
	if !ok {
		t.Fatal("valid EXIF timestamp rejected")
	}
	actual, err := ResolveDate(date, "America/New_York")
	if err != nil || actual.UTC == nil || *actual.UTC != "2020-01-01T21:34:05.123456Z" || date.Precision != "subsecond" {
		t.Fatalf("offset/fraction lost: %+v %v", actual, err)
	}
	tags["IFD0/Exif:OffsetTimeOriginal"] = json.RawMessage(`"invalid"`)
	if _, ok := exifCaptureDate(tags); ok {
		t.Fatal("invalid source offset silently replaced by library zone")
	}
}
