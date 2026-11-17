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
	tag := func(key string) string {
		var text string
		if json.Unmarshal(tags[key], &text) == nil {
			return strings.TrimRight(text, "\x00 ")
		}

		return ""
	}
	var original, fraction, offset string
	var stamp time.Time
	for _, field := range []struct{ date, fraction, offset string }{
		{"IFD0/Exif:DateTimeOriginal", "IFD0/Exif:SubSecTimeOriginal", "IFD0/Exif:OffsetTimeOriginal"},
		{"IFD0/Exif:DateTimeDigitized", "IFD0/Exif:SubSecTimeDigitized", "IFD0/Exif:OffsetTimeDigitized"},
		{"IFD0:DateTime", "IFD0/Exif:SubSecTime", "IFD0/Exif:OffsetTime"},
	} {
		text := tag(field.date)
		parsed, err := time.Parse("2006:01:02 15:04:05", text)
		if err == nil && parsed.Year() > 0 {
			original, stamp = text, parsed
			fraction, offset = tag(field.fraction), tag(field.offset)
			break
		}
	}
	if original == "" {
		return DateInput{}, false
	}
	date := DateInput{Original: original, Local: stamp.Format("2006-01-02T15:04:05"), Precision: "second"}
	if fraction != "" {
		if len(fraction) > 9 || strings.Trim(fraction, "0123456789") != "" {
			return DateInput{}, false
		}
		date.Local += "." + fraction
		date.Precision = "subsecond"
	}
	if offset != "" {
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
