package catalog

import (
	"errors"
	"testing"
	"time"
)

func intPointer(value int) *int { return &value }

func TestDatePrecisionOffsetsAndDST(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   DateInput
		policy  string
		utc     string
		assumed bool
		wantErr error
	}{
		{"assumed-UTC", DateInput{Original: "2020:01:02 03:04:05", Local: "2020-01-02T03:04:05", Precision: "second"}, "UTC", "2020-01-02T03:04:05Z", true, nil},
		{"offset-crosses-day", DateInput{Original: "2020:01:02 00:30 +0200", Local: "2020-01-02T00:30", Precision: "minute", OffsetMinutes: intPointer(120)}, "America/New_York", "2020-01-01T22:30:00Z", false, nil},
		{"subseconds-preserved", DateInput{Original: "camera timestamp .123400", Local: "2020-01-02T03:04:05.123400", Precision: "subsecond"}, "UTC", "2020-01-02T03:04:05.1234Z", true, nil},
		{"explicit-zero-offset", DateInput{Original: "offset was present", Local: "2020-01-02T03:04:05", Precision: "second", OffsetMinutes: intPointer(0)}, "UTC", "2020-01-02T03:04:05Z", false, nil},
		{"configured-camera-zone", DateInput{Original: "camera floating time", Local: "2024-07-01T12:30", Precision: "minute", Zone: "Europe/Berlin"}, "UTC", "2024-07-01T10:30:00Z", false, nil},
		{"library-policy", DateInput{Original: "camera floating time", Local: "2024-07-01T12:30", Precision: "minute"}, "America/New_York", "2024-07-01T16:30:00Z", false, nil},
		{"DST-repeat-requires-choice", DateInput{Original: "camera time", Local: "2024-11-03T01:30", Precision: "minute"}, "America/New_York", "", false, ErrAmbiguousTime},
		{"DST-earlier", DateInput{Original: "camera time", Local: "2024-11-03T01:30", Precision: "minute", Ambiguity: "earlier"}, "America/New_York", "2024-11-03T05:30:00Z", false, nil},
		{"DST-later", DateInput{Original: "camera time", Local: "2024-11-03T01:30", Precision: "minute", Ambiguity: "later"}, "America/New_York", "2024-11-03T06:30:00Z", false, nil},
		{"DST-gap", DateInput{Original: "camera time", Local: "2024-03-10T02:30", Precision: "minute"}, "America/New_York", "", false, ErrNonexistentTime},
		{"half-hour-repeat", DateInput{Original: "camera time", Local: "2024-04-07T01:45", Precision: "minute"}, "Australia/Lord_Howe", "", false, ErrAmbiguousTime},
		{"half-hour-later", DateInput{Original: "camera time", Local: "2024-04-07T01:45", Precision: "minute", Ambiguity: "later"}, "Australia/Lord_Howe", "2024-04-06T15:15:00Z", false, nil},
		{"skipped-calendar-day", DateInput{Original: "camera time", Local: "2011-12-30T12:00", Precision: "minute"}, "Pacific/Apia", "", false, ErrNonexistentTime},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolveDate(test.input, test.policy)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("expected %v, got %+v %v", test.wantErr, got, err)
				}
				return
			}
			if err != nil || got.UTC == nil || *got.UTC != test.utc || got.AssumedUTC != test.assumed || got.Original != test.input.Original || got.Local != test.input.Local || got.Precision != test.input.Precision {
				t.Fatalf("date projection changed source/precision: %+v %v", got, err)
			}
		})
	}
	for precision, local := range map[string]string{"year": "2020", "month": "2020-02", "day": "2020-02-29", "unknown": ""} {
		input := DateInput{Original: "source text", Local: local, Precision: precision}
		got, err := ResolveDate(input, "America/New_York")
		if err != nil || got.UTC != nil || got.EffectiveOffsetSeconds != nil || got.AssumedUTC || got.Local != local {
			t.Fatalf("invented instant for %s: %+v %v", precision, got, err)
		}
	}
}

func TestInvalidDatesAndNoMachineLocalDependency(t *testing.T) {
	for _, input := range []DateInput{
		{Original: "x", Local: "2020-02-30", Precision: "day"},
		{Original: "x", Local: "0000", Precision: "year"},
		{Original: "x", Local: "2020-01-01T12:00:01.1", Precision: "second"},
		{Original: "x", Local: "2020-01-01T12:00:01", Precision: "minute"},
		{Original: "x", Local: "2020-01-01T12:00:60", Precision: "second"},
		{Original: "x", Local: "2020-01-01", Precision: "unknown"},
		{Original: "x", Local: "2020", Precision: "year", Ambiguity: "earlier"},
		{Original: "", Local: "2020", Precision: "year"},
		{Original: "x", Local: "2020", Precision: "inferred"},
		{Original: "x", Local: "2020-01-01T12:00", Precision: "minute", Zone: "Local"},
		{Original: "x", Local: "2020-01-01T12:00", Precision: "minute", Zone: "No/Such_Zone"},
		{Original: "x", Local: "2020-01-01T12:00", Precision: "minute", Ambiguity: "guess"},
		{Original: "x", Local: "2020-01-01T12:00", Precision: "minute", OffsetMinutes: intPointer(900)},
		{Original: "x", Local: "2020-01-01T12:00", Precision: "minute", OffsetMinutes: intPointer(0), Zone: "UTC"},
		{Original: "x", Local: "0001-01-01T00:00", Precision: "minute", OffsetMinutes: intPointer(60)},
	} {
		if _, err := ResolveDate(input, "UTC"); err == nil {
			t.Fatalf("accepted invalid date %+v", input)
		}
	}
	input := DateInput{Original: "camera", Local: "2020-01-02T03:04", Precision: "minute"}
	if _, err := ResolveDate(input, "Local"); err == nil {
		t.Fatal("accepted machine-local timezone policy")
	}
	original := time.Local
	time.Local = time.FixedZone("test machine is not UTC", -7*3600)
	defer func() { time.Local = original }()
	value, err := ResolveDate(input, "UTC")
	if err != nil || value.UTC == nil || *value.UTC != "2020-01-02T03:04:00Z" || !value.AssumedUTC {
		t.Fatalf("date depends on machine timezone: %+v %v", value, err)
	}
}
