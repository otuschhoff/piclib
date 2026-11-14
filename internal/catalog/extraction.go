package catalog

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

func canonicalHash(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func exifCaptureDate(tags map[string]json.RawMessage) (DateInput, bool) {
	tag := func(suffix string) string {
		var text string
		if json.Unmarshal(tags["IFD0/Exif:"+suffix], &text) == nil {
			return strings.TrimRight(text, "\x00 ")
		}

		return ""
	}
	original := tag("DateTimeOriginal")
	stamp, err := time.Parse("2006:01:02 15:04:05", original)
	if err != nil {
		return DateInput{}, false
	}
	date := DateInput{Original: original, Local: stamp.Format("2006-01-02T15:04:05"), Precision: "second"}
	if fraction := tag("SubSecTimeOriginal"); fraction != "" {
		if len(fraction) > 9 || strings.Trim(fraction, "0123456789") != "" {
			return DateInput{}, false
		}
		date.Local += "." + fraction
		date.Precision = "subsecond"
	}
	if offset := tag("OffsetTimeOriginal"); offset != "" {
		if len(offset) != 6 || (offset[0] != '+' && offset[0] != '-') {
			return DateInput{}, false
		}
		parsed, err := time.Parse("-07:00", offset)
		if err != nil {
			return DateInput{}, false
		}
		_, seconds := parsed.Zone()
		minutes := seconds / 60
		date.OffsetMinutes = &minutes
	}
	if _, err := ResolveDate(date, "UTC"); err != nil {
		return DateInput{}, false
	}
	return date, true
}

func exifKeywords(tags map[string]json.RawMessage) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	found := false
	for _, key := range []string{"XMP:Subject", "XMP-dc:Subject", "IPTC:Keywords", "IPTC:Keyword", "IFD0:XPKeywords"} {
		value, ok := tags[key]
		if !ok {
			continue
		}
		var labels []string
		if err := json.Unmarshal(value, &labels); err != nil {
			var label string
			if json.Unmarshal(value, &label) != nil {
				continue
			}
			labels = []string{label}
		} else if labels == nil {
			continue
		}
		found = true
		for _, label := range labels {
			display, normalized, err := NormalizeTag(label)
			if err != nil {
				out = append(out, label)
				continue
			}
			if !seen[normalized] {
				out = append(out, display)
				seen[normalized] = true
			}
		}
	}
	return out, found
}
