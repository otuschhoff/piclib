package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestFilenameCaptureDate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, filename, local, precision string
	}{
		{"iso embedded", "Vacation 2024-02-29 edited.jpg", "2024-02-29", "day"},
		{"iso at start", "2020-01-02.jpg", "2020-01-02", "day"},
		{"US month first", "Photo on 1-2-20 at 03.04.jpg", "2020-01-02T03:04", "minute"},
		{"US one digit hour", "Photo on 12-31-99 at 9.04.jpeg", "1999-12-31T09:04", "minute"},
		{"European day first", "Photo on 31.12.99 at 23.59.jpg", "1999-12-31T23:59", "minute"},
		{"lowercase", "photo on 02.01.20 at 03.04.jpg", "2020-01-02T03:04", "minute"},
		{"century low", "Photo on 1-2-00 at 03.04.jpg", "2000-01-02T03:04", "minute"},
		{"century boundary 68", "Photo on 1-2-68 at 03.04.jpg", "2068-01-02T03:04", "minute"},
		{"century boundary 69", "Photo on 1-2-69 at 03.04.jpg", "1969-01-02T03:04", "minute"},
		{"compact timestamp", "IMG_20240229_235959 (copy).ORF", "2024-02-29T23:59:59", "second"},
		{"WhatsApp", "IMG-20240229-WA0001.jpg", "2024-02-29", "day"},
		{"WhatsApp copy", "copy_IMG-20200102-WA0123 (2).JPG", "2020-01-02", "day"},
		{"WhatsApp case", "img-19991231-wa0000.jpeg", "1999-12-31", "day"},
		{"identical matches", "2020-01-02 copy 2020-01-02.jpg", "2020-01-02", "day"},
		{"no date", "DSC0001.jpg", "", ""},
		{"directory only", "2020-01-02/DSC0001.jpg", "", ""},
		{"invalid leap day", "2023-02-29.jpg", "", ""},
		{"invalid month", "2020-13-01.jpg", "", ""},
		{"zero year", "0000-01-01.jpg", "", ""},
		{"zero day", "2020-01-00.jpg", "", ""},
		{"invalid US date", "Photo on 31-12-20 at 03.04.jpg", "", ""},
		{"invalid European date", "Photo on 12.31.20 at 03.04.jpg", "", ""},
		{"invalid hour", "Photo on 1-2-20 at 24.00.jpg", "", ""},
		{"invalid minute", "Photo on 1-2-20 at 03.60.jpg", "", ""},
		{"invalid compact time", "20200102_126000.jpg", "", ""},
		{"invalid compact leap day", "20230229_120000.jpg", "", ""},
		{"three digit compact year", "2020102_030405.jpg", "", ""},
		{"compact prefix digit", "120200102_030405.jpg", "", ""},
		{"compact suffix digit", "20200102_0304056.jpg", "", ""},
		{"ISO prefix digit", "12020-01-02.jpg", "", ""},
		{"ISO suffix digit", "2020-01-023.jpg", "", ""},
		{"invalid WhatsApp date", "IMG-20230229-WA0001.jpg", "", ""},
		{"WhatsApp needs number", "IMG-20200102-WA.jpg", "", ""},
		{"conflicting ISO dates", "2020-01-02 and 2021-01-02.jpg", "", ""},
		{"conflicting formats", "2020-01-02_IMG-20210102-WA0001.jpg", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date, ok := filenameCaptureDate(tc.filename)
			if ok != (tc.local != "") || date.Local != tc.local || date.Precision != tc.precision {
				t.Fatalf("filename %q: %+v, %v", tc.filename, date, ok)
			}
			if ok {
				if date.OffsetMinutes != nil || date.Zone != "" {
					t.Fatal("invented source timezone", date)
				}
				resolved, err := ResolveDate(date, "UTC")
				if err != nil || tc.precision == "day" && resolved.UTC != nil {
					t.Fatalf("invalid date or invented instant: %+v %v", resolved, err)
				}
			}
		})
	}
}

func TestFilenameDateBackfillReopensWithoutSourceAccess(t *testing.T) {
	ctx := context.Background()
	store, library := testStore(t)
	p, v, r, root, file := testGraph(t, store)
	name := "missing/IMG-20240229-WA0001.jpg"
	if err := store.UpdateFileLocation(ctx, file.ID, file.Revision, root.ID, name); err != nil {
		t.Fatal(err)
	}
	before, err := store.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	subject := Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}
	date, err := reopened.EffectiveDate(ctx, subject)
	if err != nil || date.Local != "2024-02-29" || date.Precision != "day" || date.UTC != nil ||
		date.SourceKind != "inferred" || date.SourceRef != "filename:file:"+string(file.ID) ||
		!strings.HasPrefix(date.SourceRevision, "filename-date:v1:") || date.Original != "20240229" {
		t.Fatalf("backfill date/provenance: %+v %v", date, err)
	}
	after, err := reopened.Photo(ctx, p.ID)
	if err != nil || after.Revision != before.Revision+1 || after.Description != before.Description {
		t.Fatalf("photo revision/annotation: %+v %v", after, err)
	}
	view, err := reopened.PhotoMetadata(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Photo.ID != p.ID {
		t.Fatal("photo identity lost")
	}
	var bucket, precision string
	if err := reopened.db.QueryRowContext(ctx, "SELECT date_bucket,date_precision FROM photo_views WHERE photo_id=?", p.ID).Scan(&bucket, &precision); err != nil || bucket != "2024-02-29" || precision != "day" {
		t.Fatalf("timeline not refreshed: %s %s %v", bucket, precision, err)
	}
	if err := reopened.backfillFilenameDates(ctx); err != nil {
		t.Fatal(err)
	}
	stable, err := reopened.Photo(ctx, p.ID)
	if err != nil || stable.Revision != after.Revision {
		t.Fatal("repeat backfill changed revision", stable, err)
	}
	moved, err := reopened.File(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.UpdateFileLocation(ctx, file.ID, moved.Revision, root.ID, "organized/2025-01-01 renamed.jpg"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.backfillFilenameDates(ctx); err != nil {
		t.Fatal(err)
	}
	history, err := reopened.MetadataValues(ctx, subject, "capture_date")
	if err != nil || len(history) != 1 || !history[0].Accepted {
		t.Fatal("repeat/managed renaming lost original inference", history, err)
	}
}

func TestFilenameDatePreservesExplicitSourcesAndHistory(t *testing.T) {
	for _, kind := range []string{"user", "sidecar", "source_catalog", "embedded"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			store, _ := testStore(t)
			p, v, r, _, file := testGraph(t, store)
			subject := Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}
			date := json.RawMessage(`{"local":"1999-01-02","original":"explicit","precision":"day"}`)
			putTestMetadata(t, store, Metadata{Subject: subject, Field: "capture_date", Value: date, SourceKind: kind, SourceRef: "explicit", SourceRevision: "1", Accepted: true})
			if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				added, err := putFilenameDate(ctx, tx, file.ID, p.ID, v.ID, r.ID, "2024-02-29.jpg")
				if added {
					t.Fatal("inferred a date despite explicit metadata")
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			values, err := store.MetadataValues(ctx, subject, "capture_date")
			if err != nil || len(values) != 1 || string(values[0].Value) != string(date) {
				t.Fatal("explicit date/history changed", values, err)
			}
		})
	}
}

func TestFilenameDateBackfillPagesAndCancellation(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	p, v, r, root, _ := testGraph(t, store)
	// Cross the 100-file boundary without creating hundreds of unrelated graphs.
	if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for i := range 105 {
			if _, err := allocate(ctx, tx, "file_instances", `INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,'missing',0,0)`,
				r.ID, root.ID, fmt.Sprintf("IMG-20240229-WA%04d.jpg", i), fmt.Sprintf("img-20240229-wa%04d.jpg", i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.backfillFilenameDates(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled backfill succeeded", err)
	}
	if err := store.backfillFilenameDates(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM metadata_values WHERE photo_id=? AND version_id=? AND representation_id=? AND source_kind='inferred' AND accepted=1", p.ID, v.ID, r.ID).Scan(&count); err != nil || count != 105 {
		t.Fatal("backfill stopped at first page", count, err)
	}
}

func TestImportDateUsesFilenameAfterEmbeddedDate(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	for _, tc := range []struct {
		name, metadata, filename, local, kind string
	}{
		{"filename", `{"tags":{}}`, "IMG-20240229-WA0001.jpg", "2024-02-29", "inferred"},
		{"EXIF priority", `{"tags":{"IFD0/Exif:DateTimeOriginal":"1999:01:02 03:04:05"}}`, "2024-02-29.jpg", "1999-01-02T03:04:05", "embedded"},
		{"EXIF digitized", `{"tags":{"IFD0/Exif:DateTimeDigitized":"1999:01:02 03:04:05"}}`, "2024-02-29.jpg", "1999-01-02T03:04:05", "embedded"},
		{"EXIF IFD date", `{"tags":{"IFD0:DateTime":"1999:01:02 03:04:05"}}`, "2024-02-29.jpg", "1999-01-02T03:04:05", "embedded"},
		{"unknown", `{"tags":{}}`, "DSC0001.jpg", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date, err := store.ImportDate(ctx, Extraction{Metadata: json.RawMessage(tc.metadata)}, tc.filename)
			if err != nil || date.Local != tc.local || date.SourceKind != tc.kind {
				t.Fatalf("import date: %+v %v", date, err)
			}
		})
	}
}
