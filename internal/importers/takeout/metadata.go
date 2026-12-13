package takeout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/importers/migration"
)

type metadata struct {
	valid, supported, partial bool
	title, description        string
	fields                    []migration.Field
	annotation                string
}

// checkJSON rejects duplicate keys at every depth, including unknown raw-only
// objects, rather than silently adopting encoding/json's last-key-wins policy.
func checkJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 32 {
			return fmt.Errorf("JSON nesting exceeds 32")
		}
		t, err := d.Token()
		if err != nil {
			return err
		}
		delim, isDelimiter := t.(json.Delim)
		if !isDelimiter {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return fmt.Errorf("duplicate or invalid JSON key %q", name)
				}
				seen[name] = true
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("exactly one JSON value required")
	}
	return nil
}

func parseMetadata(data []byte) (p metadata, findings []Finding) {
	add := func(code, detail string) {
		p.partial = true
		findings = append(findings, Finding{Code: code, Detail: detail})
	}
	if err := checkJSON(data); err != nil {
		add("invalid_json", err.Error())
		return p, findings
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		add("unsupported_metadata", "photo metadata must be a JSON object")
		return p, findings
	}
	p.valid = true
	known := map[string]bool{
		"title": true, "description": true, "imageViews": true, "creationTime": true,
		"photoTakenTime": true, "geoData": true, "geoDataExif": true,
		"url": true, "googlePhotosOrigin": true,
	}
	for key := range object {
		if !known[key] {
			// Iterate findings deterministically below.
			continue
		}
		if key != "title" && key != "description" && key != "url" {
			p.supported = true
		}
	}
	if !p.supported {
		add("unsupported_metadata", "no recognized photo metadata structure; retained raw only")
		return p, findings
	}
	// Canonical annotations are used only to detect conflicts, never to replace raw evidence.
	p.annotation, _ = migration.Canonical(data)
	var unmodeled []string
	for key := range object {
		if !known[key] {
			unmodeled = append(unmodeled, key)
		}
	}
	sort.Strings(unmodeled)
	for _, key := range unmodeled {
		add("unmodeled_metadata", "raw-only key: "+key)
	}
	for _, spec := range []struct {
		key     string
		allowed string
	}{
		{"photoTakenTime", "|timestamp|formatted|"},
		{"creationTime", "|timestamp|formatted|"},
		{"geoData", "|latitude|longitude|altitude|latitudeSpan|longitudeSpan|"},
		{"geoDataExif", "|latitude|longitude|altitude|latitudeSpan|longitudeSpan|"},
	} {
		var nested map[string]json.RawMessage
		if json.Unmarshal(object[spec.key], &nested) != nil {
			continue // Type errors are diagnosed by the field-specific parser.
		}
		var keys []string
		for key := range nested {
			if !slices.Contains(strings.Split(spec.allowed, "|"), key) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			add("unmodeled_metadata", "raw-only key: "+spec.key+"."+key)
		}
	}
	for _, item := range []struct {
		key string
		dst *string
	}{{"title", &p.title}, {"description", &p.description}} {
		if raw, exists := object[item.key]; exists {
			if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, item.dst) != nil || !validText(*item.dst, 2048) {
				*item.dst = ""
				add("invalid_"+item.key, "expected UTF-8 text of at most 2048 bytes without NUL")
			}
		}
	}
	for _, item := range []struct{ key, field string }{{"photoTakenTime", "capture_date"}, {"creationTime", "takeout_upload_date"}} {
		raw, exists := object[item.key]
		if !exists {
			continue
		}
		date, err := parseTime(raw)
		if err != nil {
			add("invalid_timestamp", item.key+": "+err.Error())
			continue
		}
		p.fields = append(p.fields, migration.Field{Name: item.field, Value: date})
	}
	var selected json.RawMessage
	conflicting := false
	for _, key := range []string{"geoData", "geoDataExif"} {
		raw, exists := object[key]
		if !exists {
			continue
		}
		location, err := parseLocation(raw)
		if err != nil {
			add("invalid_coordinates", key+": "+err.Error())
			continue
		}
		if selected == nil {
			selected = location
		} else if string(selected) != string(location) {
			conflicting = true
			add("conflicting_coordinates", "geoData differs from geoDataExif; neither promoted to location, both preserved raw")
		}
	}
	if selected != nil && !conflicting {
		p.fields = append(p.fields, migration.Field{Name: "location", Value: selected})
	}
	return p, findings
}

// This mirrors catalog.DateInput's wire format without importing catalog.
func parseTime(raw json.RawMessage) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("expected timestamp object")
	}
	var timestamp string
	if err := json.Unmarshal(object["timestamp"], &timestamp); err != nil || timestamp == "" || strings.TrimSpace(timestamp) != timestamp {
		return nil, fmt.Errorf("expected integer seconds encoded as a string")
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < -62135596800 || seconds > 253402300799 {
		return nil, fmt.Errorf("timestamp outside calendar years 0001-9999 or malformed")
	}
	return rawJSON(struct {
		Original      string `json:"original"`
		Local         string `json:"local"`
		Precision     string `json:"precision"`
		OffsetMinutes int    `json:"offsetMinutes"`
	}{timestamp, time.Unix(seconds, 0).UTC().Format("2006-01-02T15:04:05"), "second", 0}), nil
}

func parseLocation(raw json.RawMessage) (json.RawMessage, error) {
	var location struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Altitude  *float64 `json:"altitude,omitempty"`
	}
	if err := json.Unmarshal(raw, &location); err != nil || location.Latitude == nil || location.Longitude == nil {
		return nil, fmt.Errorf("numeric latitude and longitude required (zero is valid)")
	}
	lat, lon := *location.Latitude, *location.Longitude
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lon) || math.IsInf(lon, 0) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return nil, fmt.Errorf("latitude/longitude out of range")
	}
	if location.Altitude != nil {
		alt := *location.Altitude
		if math.IsNaN(alt) || math.IsInf(alt, 0) || alt < -12000 || alt > 100000 {
			return nil, fmt.Errorf("altitude out of normalized range")
		}
	}
	return rawJSON(location), nil
}
