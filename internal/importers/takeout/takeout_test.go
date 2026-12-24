package takeout

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/importers/migration"
)

func request(files ...File) Request {
	return Request{Namespace: "49dbd878-0aab-46ea-bf76-2cdebd845500", Root: "authorized-root", Boundary: "Takeout/Google Photos", Files: files}
}

func media(name string) File {
	return File{Path: "Takeout/Google Photos/" + name, SHA256: digest([]byte(name)), Format: "jpeg"}
}

func sidecar(name, raw string) File {
	return File{Path: "Takeout/Google Photos/" + name, SHA256: digest([]byte(raw)), Format: "json", Metadata: json.RawMessage(raw)}
}

const minimal = `{"title":"photo.jpg","photoTakenTime":{"timestamp":"0"},"geoData":{"latitude":0,"longitude":0}}`

func preview(t *testing.T, req Request) Report {
	t.Helper()
	r, err := Preview(req)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Ready {
		t.Fatal("expected validated manifest")
	}
	if err := r.Manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(r.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migration.Decode(string(encoded)); err != nil {
		t.Fatal(err)
	}
	return r
}

func field(t *testing.T, r Report, name string) string {
	t.Helper()
	for _, f := range r.Manifest.Assets[0].Fields {
		if f.Name == name {
			return string(f.Value)
		}
	}
	t.Fatalf("missing field %s", name)
	return ""
}

func hasFinding(r Report, code string) bool {
	for _, finding := range r.Findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}

func TestLicensedFixtures(t *testing.T) {
	tests := []struct {
		file, hash, name, method, capture, upload string
		lat, lon                                  float64
		conflicting                               bool
	}{
		{"IMG_1078-no-exif.JPG.json", "31bd17e57150a171a6dcf219fe2b463189f08d57a1ae3f3acf97d15392d27004", "IMG_1078-no-exif.JPG", "exact_legacy", "1388758853", "1515521977", 41.365038899999995, 2.1538917000000004, false},
		{"test1.jpeg.supplemental-metadata.json", "21f8fd3ed010fc92d02ca697120766d22a6c5dd2ef97f023c631543e3500cee3", "test1.jpeg", "exact_supplemental", "1716337071", "1716539968", -21.630319399999998, 152.2605444, true},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + tt.file)
			if err != nil {
				t.Fatal(err)
			}
			if digest(raw) != tt.hash {
				t.Fatal("pinned fixture bytes changed")
			}
			r := preview(t, request(media("Album/"+tt.name), sidecar("Album/"+tt.file, string(raw))))
			if r.Counts != (Counts{Files: 2, Media: 1, Sidecars: 1, Associated: 1, Assets: 1, Resources: 1, Albums: 1, MetadataBytes: len(raw)}) {
				t.Fatalf("fixture counts: %+v", r.Counts)
			}
			if r.Associations[0].Method != tt.method || r.Associations[0].Status != "associated" {
				t.Fatalf("association: %+v", r.Associations)
			}
			for _, date := range []struct{ field, timestamp string }{{"capture_date", tt.capture}, {"takeout_upload_date", tt.upload}} {
				var value map[string]any
				if err := json.Unmarshal([]byte(field(t, r, date.field)), &value); err != nil {
					t.Fatal(err)
				}
				if value["original"] != date.timestamp || value["precision"] != "second" || value["offsetMinutes"] != float64(0) {
					t.Fatalf("date value: %+v", value)
				}
			}
			if !tt.conflicting {
				if field(t, r, "capture_date") != `{"original":"1388758853","local":"2014-01-03T14:20:53","precision":"second","offsetMinutes":0}` {
					t.Fatal("capture time mismatch")
				}
				var loc struct{ Latitude, Longitude, Altitude float64 }
				if err := json.Unmarshal([]byte(field(t, r, "location")), &loc); err != nil || loc.Latitude != tt.lat || loc.Longitude != tt.lon || loc.Altitude != 90.70571428571428 {
					t.Fatalf("location %+v: %v", loc, err)
				}
			} else {
				if !hasFinding(r, "conflicting_coordinates") || !hasFinding(r, "unmodeled_metadata") || r.Complete {
					t.Fatal("supplemental fixture conflicting coordinates/people must remain reviewable")
				}
				for _, f := range r.Manifest.Assets[0].Fields {
					if f.Name == "location" {
						t.Fatal("conflicting GPS silently selected")
					}
				}
			}
			if r.Raw[0].Raw != string(raw) {
				t.Fatal("raw source changed")
			}
			var preserved struct{ Raw []MetadataRecord }
			if err := json.Unmarshal(r.Manifest.Preserved, &preserved); err != nil || preserved.Raw[0].Raw != string(raw) {
				t.Fatal("manifest lost raw source evidence", err)
			}
		})
	}
}

func TestEpochZeroGPSAndStablePreview(t *testing.T) {
	req := request(media("Album/photo.jpg"), sidecar("Album/photo.jpg.json", minimal))
	r := preview(t, req)
	if !r.Complete || field(t, r, "capture_date") != `{"original":"0","local":"1970-01-01T00:00:00","precision":"second","offsetMinutes":0}` || field(t, r, "location") != `{"latitude":0,"longitude":0}` {
		t.Fatalf("epoch/zero GPS: %+v", r)
	}
	req.Files[0], req.Files[1] = req.Files[1], req.Files[0]
	again := preview(t, req)
	if !reflect.DeepEqual(r, again) {
		t.Fatal("ordering changes report")
	}
	for _, resource := range r.Manifest.Assets[0].Versions[0].Resources {
		if resource.Path != "Takeout/Google Photos/Album/photo.jpg" || resource.Root != req.Root || resource.ReuseFile != "" {
			t.Fatal("resource escaped inherited context or invented reuse")
		}
	}
	changed := req
	changed.Files = append([]File(nil), req.Files...)
	changed.Files[0] = sidecar("Album/photo.jpg.json", minimal+"\n")
	next := preview(t, changed)
	if r.Snapshot == next.Snapshot || r.Manifest.Assets[0].ID != next.Manifest.Assets[0].ID {
		t.Fatal("raw whitespace must affect snapshot but not asset identity")
	}
}

func TestConservativeAssociations(t *testing.T) {
	t.Run("unique title fallback", func(t *testing.T) {
		r := preview(t, request(media("Album/photo.jpg"), sidecar("Album/shortened.json", minimal)))
		if r.Associations[0].Method != "title" || r.Associations[0].Status != "associated" {
			t.Fatalf("%+v", r.Associations)
		}
	})
	t.Run("no fuzzy or cross folder fallback", func(t *testing.T) {
		r := preview(t, request(media("Album/photo.jpg"), media("photo.jpeg"), sidecar("Other/shortened.json", minimal)))
		if r.Associations[0].Status != "missing" || r.Counts.Associated != 0 || r.Complete {
			t.Fatalf("%+v", r.Associations)
		}
	})
	t.Run("competing sidecars require manual resolution", func(t *testing.T) {
		req := request(media("Album/photo.jpg"), media("Other/other.jpg"),
			sidecar("Album/photo.jpg.json", minimal), sidecar("Album/photo.jpg.supplemental-metadata.json", minimal))
		r := preview(t, req)
		if r.Counts.Associated != 0 || !hasFinding(r, "sidecar_ambiguous") {
			t.Fatal("competing metadata silently assigned")
		}
		req.Choices = []Choice{{req.Files[2].Path, req.Files[0].Path}}
		resolved := preview(t, req)
		if resolved.Counts.Associated != 1 || resolved.Associations[0].Method != "manual" || r.Snapshot == resolved.Snapshot {
			t.Fatal("explicit resolution not respected")
		}
		for _, invalid := range [][]Choice{
			{{req.Files[2].Path, "outside.jpg"}},
			{{req.Files[2].Path, req.Files[0].Path}, {req.Files[3].Path, req.Files[0].Path}},
			{{req.Files[2].Path, req.Files[0].Path}, {req.Files[2].Path, req.Files[1].Path}},
			{{req.Files[0].Path, req.Files[1].Path}},
			{{req.Files[2].Path, req.Files[3].Path}},
		} {
			req.Choices = invalid
			if report, err := Preview(req); err == nil || report.Ready || report.Manifest.Format != "" {
				t.Fatal("accepted invalid/reused resolution", invalid)
			}
		}
	})
}

func TestPartialBatchDisablesTitleFallback(t *testing.T) {
	selected := media("Album/photo.jpg")
	outsideSubset := media("Album/source.jpg")
	metadata := sidecar("Album/source.jpg.json", minimal) // title is photo.jpg.
	full := preview(t, request(selected, outsideSubset, metadata))
	if full.Associations[0].Media != outsideSubset.Path || full.Associations[0].Method != "exact_legacy" {
		t.Fatal("complete inventory should associate metadata with its exact source filename")
	}

	req := request(selected, metadata)
	req.Partial = true
	batch := preview(t, req)
	if !batch.Partial || batch.Complete || !hasFinding(batch, "partial_batch") ||
		batch.Counts.Associated != 0 || batch.Associations[0].Status != "missing" ||
		batch.Associations[0].Media != "" || len(batch.Associations[0].Candidates) != 0 {
		t.Fatal("incomplete media universe must not create an apparently unique title association")
	}
	for _, entry := range batch.Coverage {
		if entry.Scope != "selected_batch" {
			t.Fatal("coverage lacks explicit selected-batch scope")
		}
	}
	var preserved struct {
		Partial     bool   `json:"partial"`
		CountsScope string `json:"countsScope"`
	}
	if err := json.Unmarshal(batch.Manifest.Preserved, &preserved); err != nil ||
		!preserved.Partial || preserved.CountsScope != "selected_batch" {
		t.Fatal("manifest lacks selected-batch provenance", err)
	}

	req.Choices = []Choice{{Sidecar: metadata.Path, Media: selected.Path}}
	manual := preview(t, req)
	if manual.Counts.Associated != 1 || manual.Associations[0].Method != "manual" ||
		manual.Associations[0].Media != selected.Path || manual.Complete || !hasFinding(manual, "partial_batch") {
		t.Fatal("partial batches must permit explicit manual choices without claiming collection completeness")
	}
	again := preview(t, req)
	if !reflect.DeepEqual(manual, again) {
		t.Fatal("partial batch preview is not deterministic")
	}
}

func TestPartialBatchKeepsExactAssociations(t *testing.T) {
	for _, suffix := range []string{".json", ".supplemental-metadata.json"} {
		t.Run(suffix, func(t *testing.T) {
			req := request(media("Album/photo.jpg"), sidecar("Album/photo.jpg"+suffix, minimal))
			full := preview(t, req)
			if !full.Complete || full.Partial || full.Coverage[0].Scope != "supplied_inventory" {
				t.Fatal("complete inventory behavior changed")
			}
			req.Partial = true
			batch := preview(t, req)
			if !batch.Ready || batch.Complete || batch.Counts.Associated != 1 ||
				batch.Associations[0].Media != req.Files[0].Path ||
				batch.Associations[0].Method != full.Associations[0].Method ||
				len(batch.Findings) != 1 || batch.Findings[0].Code != "partial_batch" {
				t.Fatal("exact associations must remain usable in partial batches")
			}
			if batch.Snapshot == full.Snapshot || batch.Manifest.Assets[0].ID != full.Manifest.Assets[0].ID {
				t.Fatal("selection scope must change snapshot without changing stable source IDs")
			}
		})
	}
}

func TestTruncatedAndNumberedSupplementalSidecars(t *testing.T) {
	req := request(
		media("Album/IMG_1234.jpg"),
		sidecar("Album/IMG_1234.jpg.supplemental-metadat.json", minimal),
		media("Album/IMG_5678(1).jpg"),
		sidecar("Album/IMG_5678.jpg.supplemental-metadata(1).json", minimal),
		media("Album/IMG_9999(2).jpg"),
		sidecar("Album/IMG_9999.jpg.suppl(2).json", minimal),
	)
	r := preview(t, req)
	if !r.Ready || !r.Complete || r.Counts.Associated != 3 {
		t.Fatalf("expected all 3 truncated/numbered sidecars associated cleanly: counts=%+v findings=%+v", r.Counts, r.Findings)
	}
}

func TestMalformedAndUnsupportedEvidence(t *testing.T) {
	tests := []struct{ raw, finding string }{
		{`{"title":"photo.jpg",`, "invalid_json"},
		{`{"photoTakenTime":{"timestamp":"0","timestamp":"1"}}`, "invalid_json"},
		{`{"photoTakenTime":{"timestamp":"0"},"unknown":{"a":1,"\u0061":2}}`, "invalid_json"},
		{`{"photoTakenTime":{"timestamp":"0"}} {}`, "invalid_json"},
		{`{"photoTakenTime":{"timestamp":"99999999999999999999"}}`, "invalid_timestamp"},
		{`{"photoTakenTime":{"timestamp":"253402300800"}}`, "invalid_timestamp"},
		{`{"photoTakenTime":{"timestamp":"1.5"}}`, "invalid_timestamp"},
		{`{"photoTakenTime":{"timestamp":0}}`, "invalid_timestamp"},
		{`{"photoTakenTime":null}`, "invalid_timestamp"},
		{`{"geoData":{"latitude":91,"longitude":0}}`, "invalid_coordinates"},
		{`{"geoData":{"latitude":0,"longitude":181}}`, "invalid_coordinates"},
		{`{"geoData":{"latitude":0}}`, "invalid_coordinates"},
		{`{"geoData":{"latitude":null,"longitude":0}}`, "invalid_coordinates"},
		{`{"geoData":{"latitude":0,"longitude":0,"altitude":100001}}`, "invalid_coordinates"},
		{`{"title":5,"photoTakenTime":{"timestamp":"0"}}`, "invalid_title"},
		{`{"photoTakenTime":{"timestamp":"0"},"description":null}`, "invalid_description"},
		{`{"albumData":{"title":"Trip"}}`, "unsupported_metadata"},
		{`[{"photoTakenTime":{"timestamp":"0"}}]`, "unsupported_metadata"},
		{`null`, "unsupported_metadata"},
		{`{"photoTakenTime":{"timestamp":"0"},"futureSchema":42}`, "unmodeled_metadata"},
		{`{"photoTakenTime":{"timestamp":"0","futureSchema":42}}`, "unmodeled_metadata"},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			r := preview(t, request(media("photo.jpg"), sidecar("photo.jpg.json", tt.raw)))
			if !hasFinding(r, tt.finding) || r.Complete || r.Raw[0].Raw != tt.raw {
				t.Fatalf("raw preservation/coverage: %+v", r)
			}
			if len(r.Coverage) != 2 {
				t.Fatal("coverage omitted files")
			}
		})
	}
}

func TestAlbumCopiesKeepConflictingEvidence(t *testing.T) {
	a, b := media("Album A/photo.jpg"), media("Album B/photo.jpg")
	b.SHA256 = a.SHA256
	r := preview(t, request(a, b, sidecar("Album A/photo.jpg.json", minimal),
		sidecar("Album B/photo.jpg.json", strings.Replace(minimal, `"0"`, `"1"`, 1))))
	if r.Counts.Assets != 2 || r.Counts.Albums != 2 || r.Counts.Resources != 2 || !hasFinding(r, "conflicting_annotations") || !hasFinding(r, "duplicate_content") {
		t.Fatalf("duplicate evidence: %+v", r)
	}
	for i, album := range r.Manifest.Albums {
		if len(album.Assets) != 1 || album.Assets[0] != r.Manifest.Assets[i].ID {
			t.Fatal("album membership lost")
		}
	}
	if string(r.Manifest.Assets[0].Fields[0].Value) == string(r.Manifest.Assets[1].Fields[0].Value) || len(r.Raw) != 2 {
		t.Fatal("conflicting annotations collapsed")
	}
}

func TestInheritedContextAndLimits(t *testing.T) {
	base := request(media("photo.jpg"), sidecar("photo.jpg.json", minimal))
	tests := []struct {
		name string
		edit func(*Request)
	}{
		{"namespace", func(r *Request) { r.Namespace = "not-a-uuid" }},
		{"noncanonical namespace", func(r *Request) { r.Namespace = strings.ToUpper(r.Namespace) }},
		{"root", func(r *Request) { r.Root = "" }},
		{"boundary traversal", func(r *Request) { r.Boundary = "../outside" }},
		{"outside boundary", func(r *Request) { r.Files[0].Path = "Takeout/Other/photo.jpg" }},
		{"boundary prefix sibling", func(r *Request) { r.Files[0].Path = r.Boundary + "Other/photo.jpg" }},
		{"path traversal", func(r *Request) { r.Files[0].Path = "../photo.jpg" }},
		{"absolute path", func(r *Request) { r.Files[0].Path = "/photo.jpg" }},
		{"duplicate path", func(r *Request) { r.Files = append(r.Files, r.Files[0]) }},
		{"hash mismatch", func(r *Request) { r.Files[1].Metadata = append(r.Files[1].Metadata, ' ') }},
		{"hash malformed", func(r *Request) { r.Files[0].SHA256 = "bad" }},
		{"invented classification", func(r *Request) { r.Files[1].Format = "jpeg" }},
		{"missing JSON bytes", func(r *Request) { r.Files[1].Metadata = nil }},
		{"sidecar limit", func(r *Request) { r.Files[1] = sidecar("photo.jpg.json", strings.Repeat(" ", MaxSidecarBytes+1)) }},
		{"inventory limit", func(r *Request) { r.Files = make([]File, MaxFiles+1) }},
		{"normalized asset limit", func(r *Request) {
			r.Files = nil
			for i := 0; i < 101; i++ {
				r.Files = append(r.Files, media(fmt.Sprintf("%d.jpg", i)))
			}
		}},
		{"JSON only cannot fake ready", func(r *Request) { r.Files = r.Files[1:] }},
		{"aggregate raw limit", func(r *Request) {
			r.Files = r.Files[:1]
			for i := 0; i < 9; i++ {
				r.Files = append(r.Files, sidecar(fmt.Sprintf("%d.json", i), strings.Repeat(" ", MaxSidecarBytes)))
			}
		}},
		{"encoded manifest limit", func(r *Request) {
			r.Files = r.Files[:1]
			raw := `{"future":"` + strings.Repeat(`\\`, 32000) + `"}`
			for i := 0; i < 8; i++ {
				r.Files = append(r.Files, sidecar(fmt.Sprintf("%d.json", i), raw))
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := base
			req.Files = append([]File(nil), base.Files...)
			for i := range req.Files {
				req.Files[i].Metadata = append(json.RawMessage(nil), req.Files[i].Metadata...)
			}
			tt.edit(&req)
			r, err := Preview(req)
			if err == nil || r.Ready || r.Complete || r.Manifest.Format != "" {
				t.Fatal("invalid context/limit produced usable or truncated manifest", err)
			}
		})
	}
	t.Run("unsupported caller format is not rediscovered", func(t *testing.T) {
		m := media("photo.jpg")
		m.Format = "heic"
		r := preview(t, request(m))
		resource := r.Manifest.Assets[0].Versions[0].Resources[0]
		if resource.Kind != "artifact" || resource.Availability != "unsupported" || resource.Format != "heic" || !hasFinding(r, "unsupported_media") {
			t.Fatal("guessed media type from filename")
		}
	})
	t.Run("maximum normalized batch is accepted", func(t *testing.T) {
		req := request()
		for i := 0; i < 100; i++ {
			name := fmt.Sprintf("Album/%03d.jpg", i)
			req.Files = append(req.Files, media(name), sidecar(name+".json", minimal))
		}
		r := preview(t, req)
		if !r.Complete || r.Counts.Assets != 100 || r.Counts.Resources != 100 || r.Counts.Associated != 100 {
			t.Fatalf("maximum batch incorrectly truncated or incomplete: %+v", r.Counts)
		}
	})
}
