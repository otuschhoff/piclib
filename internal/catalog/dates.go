package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	_ "time/tzdata"
	"unicode/utf8"
)

var (
	ErrAmbiguousTime   = errors.New("ambiguous local date: choose earlier or later explicitly")
	ErrNonexistentTime = errors.New("nonexistent local date")
	dateLayouts        = map[string]struct{ layout, pattern string }{
		"year":      {"2006", `^\d{4}$`},
		"month":     {"2006-01", `^\d{4}-\d{2}$`},
		"day":       {"2006-01-02", `^\d{4}-\d{2}-\d{2}$`},
		"minute":    {"2006-01-02T15:04", `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$`},
		"second":    {"2006-01-02T15:04:05", `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}$`},
		"subsecond": {"2006-01-02T15:04:05.999999999", `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{1,9}$`},
	}
)

// DateInput retains the source text independently from its parsed wall-clock value.
// Zone is an explicit source/camera policy, never the machine's implicit local zone.
type DateInput struct {
	Original      string `json:"original"`
	Local         string `json:"local"`
	Precision     string `json:"precision"`
	OffsetMinutes *int   `json:"offsetMinutes,omitempty"`
	Zone          string `json:"zone,omitempty"`
	Ambiguity     string `json:"ambiguity,omitempty"`
}

type DateValue struct {
	DateInput
	UTC                    *string `json:"utc,omitempty"`
	EffectiveZone          string  `json:"effectiveZone,omitempty"`
	EffectiveOffsetSeconds *int    `json:"effectiveOffsetSeconds,omitempty"`
	AssumedUTC             bool    `json:"assumedUTC"`
	SourceKind             string  `json:"sourceKind,omitempty"`
	SourceRef              string  `json:"sourceRef,omitempty"`
	SourceRevision         string  `json:"sourceRevision,omitempty"`
	PolicyRevision         int64   `json:"policyRevision,omitempty"`
}

func validateZone(zone string) (*time.Location, error) {
	if zone == "" || zone == "Local" || !text(zone, 256) {
		return nil, fmt.Errorf("timezone must be explicit UTC or an IANA zone, not Local")
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", zone, err)
	}
	return location, nil
}

func ResolveDate(input DateInput, libraryZone string) (DateValue, error) {
	value := DateValue{DateInput: input}
	if !utf8.ValidString(input.Original) || len(input.Original) > 65536 || !text(input.Local, 128) {
		return DateValue{}, fmt.Errorf("invalid original/local date text")
	}
	if input.Precision == "unknown" {
		if input.Local != "" || input.OffsetMinutes != nil || input.Zone != "" || input.Ambiguity != "" {
			return DateValue{}, fmt.Errorf("unknown dates must not contain invented calendar/timezone values")
		}
		return value, nil
	}
	definition, ok := dateLayouts[input.Precision]
	if !ok || input.Original == "" || !regexp.MustCompile(definition.pattern).MatchString(input.Local) {
		return DateValue{}, fmt.Errorf("invalid date precision or wall-clock syntax")
	}
	wall, err := time.Parse(definition.layout, input.Local)
	if err != nil || wall.Year() < 1 {
		return DateValue{}, errors.Join(fmt.Errorf("invalid calendar date %q", input.Local), err)
	}
	if input.Ambiguity != "" && input.Ambiguity != "earlier" && input.Ambiguity != "later" {
		return DateValue{}, fmt.Errorf("date ambiguity must be empty, earlier, or later")
	}
	if input.OffsetMinutes != nil && (input.Zone != "" || input.Ambiguity != "" || *input.OffsetMinutes < -14*60 || *input.OffsetMinutes > 14*60) {
		return DateValue{}, fmt.Errorf("source offset must be within +/-14 hours and not combined with a zone/ambiguity policy")
	}
	if input.Zone != "" {
		if _, err := validateZone(input.Zone); err != nil {
			return DateValue{}, err
		}
	}
	if input.Precision == "year" || input.Precision == "month" || input.Precision == "day" {
		if input.Ambiguity != "" {
			return DateValue{}, fmt.Errorf("partial calendar dates have no ambiguous instant")
		}
		return value, nil
	}
	var instant time.Time
	var offset int
	if input.OffsetMinutes != nil {
		offset = *input.OffsetMinutes * 60
		instant = wall.Add(-time.Duration(offset) * time.Second)
		value.EffectiveZone = "source-offset"
	} else {
		zone := input.Zone
		if zone == "" {
			zone = libraryZone
		}
		location, err := validateZone(zone)
		if err != nil {
			return DateValue{}, err
		}
		value.EffectiveZone = zone
		value.AssumedUTC = input.Zone == "" && zone == "UTC"
		// Enumerate nearby offsets rather than accepting time.Date's silent choice
		// for skipped/repeated times, including half-hour and date-line transitions.
		offsets := make(map[int]bool)
		for hour := -48; hour <= 48; hour++ {
			_, seconds := wall.Add(time.Duration(hour) * time.Hour).In(location).Zone()
			offsets[seconds] = true
		}
		var candidates []time.Time
		for seconds := range offsets {
			candidate := wall.Add(-time.Duration(seconds) * time.Second)
			local := candidate.In(location)
			if local.Year() == wall.Year() && local.YearDay() == wall.YearDay() &&
				local.Hour() == wall.Hour() && local.Minute() == wall.Minute() &&
				local.Second() == wall.Second() && local.Nanosecond() == wall.Nanosecond() {
				candidates = append(candidates, candidate)
			}
		}
		slices.SortFunc(candidates, func(a, b time.Time) int { return a.Compare(b) })
		if len(candidates) == 0 {
			return DateValue{}, fmt.Errorf("%w: %s in %s", ErrNonexistentTime, input.Local, zone)
		}
		if len(candidates) > 1 && input.Ambiguity == "" {
			return DateValue{}, fmt.Errorf("%w: %s in %s", ErrAmbiguousTime, input.Local, zone)
		}
		instant = candidates[0]
		if input.Ambiguity == "later" {
			instant = candidates[len(candidates)-1]
		}
		_, offset = instant.In(location).Zone()
	}
	if instant.Year() < 1 || instant.Year() > 9999 {
		return DateValue{}, fmt.Errorf("effective UTC is outside supported calendar range")
	}
	utc := instant.UTC().Format(time.RFC3339Nano)
	value.UTC, value.EffectiveOffsetSeconds = &utc, &offset
	return value, nil
}
