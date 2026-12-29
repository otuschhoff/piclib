package organize

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func testFile() File {
	return File{Photo: "1", Version: "1", Representation: "1", ID: "1", Root: "1", VersionNumber: 1, Path: "original.JPG", Format: "jpeg", Revision: 1, Signature: source.Signature{Size: 10}, Date: catalog.DateValue{DateInput: catalog.DateInput{Precision: "unknown"}}}
}
func options() Options { return Options{BaseBytes: 20, NameBytes: 255, PathBytes: 1023} }
func resolved(t *testing.T, input catalog.DateInput) catalog.DateValue {
	t.Helper()
	if input.Original == "" {
		input.Original = input.Local
	}
	value, err := catalog.ResolveDate(input, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func TestExactNamingDatePrecisionAndUTCRollover(t *testing.T) {
	offset := 120
	for _, test := range []struct {
		name          string
		date          catalog.DateInput
		want, warning string
	}{
		{"utc-year-rollover", catalog.DateInput{Local: "2024-01-01T00:15:07", Precision: "second", OffsetMinutes: &offset}, "2023/2023-12/2023-12-31 - 22-15-07 - Summer (1).jpg", ""},
		{"minute-placeholder", catalog.DateInput{Local: "2024-01-01T00:15", Precision: "minute"}, "2024/2024-01/2024-01-01 - 00-15-00 - Summer (1).jpg", "placeholder"},
		{"subsecond", catalog.DateInput{Local: "2024-01-01T00:15:07.123456789", Precision: "subsecond"}, "2024/2024-01/2024-01-01 - 00-15-07 - Summer (1).jpg", "UTC is assumed"},
		{"year", catalog.DateInput{Local: "2024", Precision: "year"}, "2024/2024 - Summer (1).jpg", ""},
		{"month", catalog.DateInput{Local: "2024-02", Precision: "month"}, "2024/2024-02/2024-02 - Summer (1).jpg", ""},
		{"day", catalog.DateInput{Local: "2024-02-29", Precision: "day"}, "2024/2024-02/2024-02-29 - Summer (1).jpg", ""},
		{"unknown", catalog.DateInput{Precision: "unknown"}, "UnknownDate/undated - Summer (1).jpg", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := testFile()
			file.Description = "Summer"
			file.Date = resolved(t, test.date)
			before := file
			plan, err := Build([]File{file}, options())
			if err != nil || len(plan.Items) != 1 || plan.Items[0].Destination != test.want || len(plan.Items[0].Errors) > 0 {
				t.Fatalf("%+v %v", plan, err)
			}
			if test.warning != "" && !strings.Contains(strings.Join(plan.Items[0].Warnings, " "), test.warning) {
				t.Fatal("missing precision/policy warning")
			}
			if !reflect.DeepEqual(file, before) {
				t.Fatal("planner mutated input")
			}
		})
	}
}
func TestNamingQualifiesAllVersionsRepresentationsAndCopies(t *testing.T) {
	a := testFile()
	a.Description = "Summer"
	b := a
	b.ID = "2"
	b.Path = "copy.jpg"
	c := a
	c.ID = "3"
	c.Representation = "2"
	d := a
	d.ID = "4"
	d.Version = "2"
	d.VersionNumber = 2
	d.Representation = "3"
	plan, err := Build([]File{d, c, b, a}, options())
	if err != nil {
		t.Fatal(err)
	}
	for i, ending := range []string{"Summer - r1 - copy1 (1).jpg", "Summer - r1 - copy2 (1).jpg", "Summer - r2 (1).jpg", "Summer - v2 (1).jpg"} {
		if !strings.HasSuffix(plan.Items[i].Destination, ending) {
			t.Fatalf("missing structural qualifiers: %+v", plan)
		}
	}
	opts := options()
	opts.LabelOriginal = true
	plan, err = Build([]File{a}, opts)
	if err != nil || !strings.HasSuffix(plan.Items[0].Destination, "Summer - v1 (1).jpg") {
		t.Fatalf("%+v %v", plan, err)
	}
}
func TestSafeReadableDescriptionsAndCompleteGrowingIDs(t *testing.T) {
	for _, id := range []catalog.ID{"z", "10", "zz", "100", "7zzzzzzzzzzzz"} {
		file := testFile()
		file.Photo = id
		file.Description = strings.Repeat("界", 60)
		file.Sidecar = &Sidecar{Path: "original.JPG.xmp", Signature: source.Signature{Size: 3}}
		opts := options()
		opts.NameBytes = 64
		opts.Prefix = "organized"
		plan, err := Build([]File{file}, opts)
		if err != nil {
			t.Fatal(err)
		}
		item := plan.Items[0]
		base := item.Destination[strings.LastIndex(item.Destination, "/")+1:]
		if len(item.Errors) > 0 || len(base)+4 > 64 || !utf8.ValidString(base) || !strings.HasSuffix(base, " ("+string(id)+").jpg") || item.SidecarDestination != item.Destination+".xmp" || plan.RequiredBytes != 13 {
			t.Fatalf("ID/sidecar/name budget %+v", plan)
		}
		opts.PathBytes = 80
		plan, err = Build([]File{file}, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Items[0].Errors) == 0 && opts.BaseBytes+len(plan.Items[0].SidecarDestination) > 80 {
			t.Fatal("absolute path byte budget exceeded")
		}
	}
	for _, input := range []string{"CON", "NUL", "..", "  <>:/\\|?*  "} {
		file := testFile()
		file.Description = input
		plan, err := Build([]File{file}, options())
		if err != nil || !strings.HasSuffix(plan.Items[0].Destination, " - photo (1).jpg") || len(plan.Items[0].Warnings) == 0 {
			t.Fatalf("reserved description %q: %+v %v", input, plan, err)
		}
	}
	if CollisionKey("E\u0301COLE.JPG") != CollisionKey("école.jpg") {
		t.Fatal("case/NFC collision key mismatch")
	}
}
func TestDescriptionBoundaryAndSharedRAWJPEGBasename(t *testing.T) {
	for _, text := range []string{strings.Repeat("a", 59) + " " + "tail", strings.Repeat("a", 59) + "." + "tail", strings.Repeat(".", 60) + "tail"} {
		file := testFile()
		file.Description = text
		plan, err := Build([]File{file}, options())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(plan.Items[0].Destination, "  (") || strings.Contains(plan.Items[0].Destination, ". (") || len(plan.Items[0].Errors) > 0 {
			t.Fatalf("truncation introduced trailing whitespace/dots %+v", plan)
		}
	}
	jpeg := testFile()
	jpeg.Description = "Same photo"
	raw := jpeg
	raw.ID = "2"
	raw.Representation = "2"
	raw.Format = "orf"
	raw.Path = "original.ORF"
	plan, err := Build([]File{raw, jpeg}, options())
	if err != nil || strings.TrimSuffix(plan.Items[0].Destination, ".jpg") != strings.TrimSuffix(plan.Items[1].Destination, ".orf") {
		t.Fatalf("RAW/JPEG basenames differ %+v %v", plan, err)
	}
}

func TestPlannerRejectsUnsafeBoundsAndUnresolvedDates(t *testing.T) {
	file := testFile()
	for _, prefix := range []string{"../escape", "/absolute", "a//b", "a.photoslibrary/inside"} {
		opts := options()
		opts.Prefix = prefix
		if _, err := Build([]File{file}, opts); err == nil {
			t.Fatalf("unsafe prefix %q", prefix)
		}
	}
	if _, err := Build([]File{file, file}, options()); err == nil {
		t.Fatal("duplicate file accepted")
	}
	file.Date = catalog.DateValue{DateInput: catalog.DateInput{Local: "2024-11-03T01:30", Precision: "minute", Zone: "America/New_York"}}
	file.DateIssue = "ambiguous local date"
	plan, err := Build([]File{file}, options())
	if err != nil || len(plan.Items[0].Errors) == 0 || plan.Items[0].Destination != "" {
		t.Fatalf("invented filename for unresolved date: %+v %v", plan, err)
	}
	file = testFile()
	file.Signature.Size = -1
	if _, err := Build([]File{file}, options()); err == nil {
		t.Fatal("negative byte estimate accepted")
	}
}

func TestCleanManagedNameStripsPriorManagedSuffixesWhatsAppAndCopyNumbers(t *testing.T) {
	cases := map[string]string{
		"2023-12-28 - 13-57-49 - IMG-20231228-WA0001.jpg - v1 (86m)": "(no name)",
		"2024-05-05 - 14-41-42 - 20240505_164142(1).jpg - v1 (86n)":  "(no name)",
		"2025-09-25 - 22-07-13 - (no name) - v1 (86t)":               "(no name)",
		"2025-09-25 - 22-07-13 - Beach Sunset - v1 (86t)":            "Beach Sunset",
		"Native conflict draft":                                      "Native conflict draft",
	}
	for input, want := range cases {
		if got := CleanManagedName(input, true); got != want {
			t.Fatalf("CleanManagedName(%q, true) = %q, want %q", input, got, want)
		}
	}
}
