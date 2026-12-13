package scanning

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/metasync"
)

func TestAuthorizedScanImportsScopedXMPKeywordsPreservesOverrideAndOriginal(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	filename := filepath.Join(path, "keywords.jpg")
	photo(t, filename)
	raster, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{"Cafe\u0301", "Café", "Straße", "STRASSE", "flat / keyword"}
	var source bytes.Buffer
	if _, err := metasync.RewriteJPEG(ctx, bytes.NewReader(raster), &source, metasync.Metadata{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, source.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	originalExtract := s.Extract
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		x, err := originalExtract(ctx, file)
		if err != nil {
			return x, err
		}
		m, err := (metadata.Reader{}).ReadFile(ctx, file)
		if err != nil {
			return x, err
		}
		x.Metadata, err = json.Marshal(m)
		return x, err
	}
	scan := complete(t, s, root.ID, "xmp-keywords")
	if scan.State != "completed" || scan.Cataloged != 1 {
		t.Fatal(scan)
	}
	file, err := store.ObservedPath(ctx, root.ID, "keywords.jpg")
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.TagSelection(ctx, []catalog.ID{file.PhotoID}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for _, tag := range page.Tags {
		labels = append(labels, tag.Label)
	}
	slices.Sort(labels)
	if !slices.Equal(labels, []string{"Café", "Straße", "flat / keyword"}) {
		t.Fatal("scan normalized identities incorrectly", labels)
	}
	rep, err := store.Representation(ctx, file.RepresentationID)
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := store.MetadataValues(ctx, catalog.Subject{Photo: file.PhotoID, Version: &rep.VersionID, Representation: &rep.ID}, "tags")
	if err != nil || len(scoped) != 1 || !scoped[0].Accepted || scoped[0].SourceRef != "file:"+string(file.ID) {
		t.Fatal("scope/provenance lost", scoped, err)
	}
	p, err := store.Photo(ctx, file.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	explicit := []string{"Explicit only"}
	if err := store.EditMetadata(ctx, p.ID, p.Revision, catalog.MetadataEdit{Tags: &explicit}); err != nil {
		t.Fatal(err)
	}
	if scan := complete(t, s, root.ID, "xmp-repeat"); scan.State != "completed" {
		t.Fatal(scan)
	}
	page, err = store.TagSelection(ctx, []catalog.ID{file.PhotoID}, "", 100)
	if err != nil || len(page.Tags) != 1 || page.Tags[0].Label != "Explicit only" {
		t.Fatal("rescan superseded explicit override", page, err)
	}
	p, err = store.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EditMetadata(ctx, p.ID, p.Revision, catalog.MetadataEdit{Clear: []string{"tags"}}); err != nil {
		t.Fatal(err)
	}
	page, err = store.TagSelection(ctx, []catalog.ID{file.PhotoID}, "", 100)
	if err != nil || len(page.Tags) != 3 {
		t.Fatal("reset lost scoped keywords", page, err)
	}
	var keyword catalog.Tag
	for _, membership := range page.Tags {
		if membership.Label == "Café" {
			keyword = membership.Tag
		}
	}
	p, err = store.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	explicit = []string{"Café", "explicit kept"}
	if err := store.EditMetadata(ctx, p.ID, p.Revision, catalog.MetadataEdit{Tags: &explicit}); err != nil {
		t.Fatal(err)
	}
	keyword, err = store.Tag(ctx, keyword.ID)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.ManageTag(ctx, keyword.ID, keyword.Revision, "delete", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if scan := complete(t, s, root.ID, "deleted-keyword-repeat"); scan.State != "completed" {
		t.Fatal(scan)
	}
	page, err = store.TagSelection(ctx, []catalog.ID{p.ID}, "", 100)
	if err != nil || len(page.Tags) != 1 || page.Tags[0].Label != "explicit kept" {
		t.Fatal("authorized rescan resurrected deleted source spelling", page, err)
	}
	if _, err := store.RestoreTagHistory(ctx, keyword.ID, deleted.HistoryID, deleted.Tag.Revision); err != nil {
		t.Fatal("stable rescan prevented exact explicit-edge recovery", err)
	}
	page, err = store.TagSelection(ctx, []catalog.ID{p.ID}, "", 100)
	if err != nil || len(page.Tags) != 2 {
		t.Fatal("recovery flattened source-only keywords", page, err)
	}
	after, err := os.ReadFile(filename)
	if err != nil || !bytes.Equal(after, source.Bytes()) {
		t.Fatal("scan/catalog wrote original", err)
	}
	afterInfo, err := os.Stat(filename)
	if err != nil || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("scan/catalog changed original mtime", err)
	}
}

func TestPartialMetadataRecoversWithoutChangingSourceIdentity(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	original := s.Extract
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		info, err := original(ctx, file)
		info.Metadata = json.RawMessage("null")
		info.Warnings = []string{"embedded_metadata_failed"}
		return info, err
	}

	first := complete(t, s, root.ID, "partial-metadata-initial")
	if first.Cataloged != 1 {
		t.Fatalf("valid image not cataloged: %+v", first)
	}
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		info, err := original(ctx, file)
		info.Metadata = json.RawMessage(`{"tags":{"IFD0:Make":"recovered camera"}}`)
		return info, err
	}
	complete(t, s, root.ID, "partial-metadata-recovered")
	current, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil || current.ID != old.ID || string(current.Extraction.Metadata) == "null" {
		t.Fatalf("partial extraction stuck or identity changed: %+v %v", current, err)
	}
	representation, err := store.Representation(ctx, current.RepresentationID)
	if err != nil {
		t.Fatal(err)
	}
	subject := catalog.Subject{Photo: current.PhotoID, Version: &representation.VersionID, Representation: &representation.ID}
	value, err := store.EffectiveMetadata(ctx, subject, "exif.IFD0:Make")
	if err != nil || value.Value == nil || string(value.Value.Value) != `"recovered camera"` {
		t.Fatalf("recovered extraction absent from effective provenance: %+v %v", value, err)
	}
}

func TestFilenameDatesDuringScanPreserveExplicitDatesAndSources(t *testing.T) {
	s, store, _, root, directory := setup(t)
	ctx := context.Background()
	cases := []struct{ name, local, precision, kind string }{
		{"Vacation 2024-02-29 edited.jpg", "2024-02-29", "day", "inferred"},
		{"Photo on 1-2-20 at 03.04.jpg", "2020-01-02T03:04", "minute", "inferred"},
		{"Photo on 31.12.99 at 23.59.jpg", "1999-12-31T23:59", "minute", "inferred"},
		{"20240229_235959.jpg", "2024-02-29T23:59:59", "second", "inferred"},
		{"IMG-20240229-WA0001.jpg", "2024-02-29", "day", "inferred"},
		{"explicit 2024-02-29.jpg", "1999-01-02T03:04:05", "second", "embedded"},
	}
	before := map[string][]byte{}
	for _, tc := range cases {
		filename := filepath.Join(directory, tc.name)
		photo(t, filename)
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		before[tc.name] = data
	}
	extract := s.Extract
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		x, err := extract(ctx, file)
		if filepath.Base(file.Name()) == "explicit 2024-02-29.jpg" {
			x.Metadata = json.RawMessage(`{"tags":{"IFD0/Exif:DateTimeOriginal":"1999:01:02 03:04:05"}}`)
		}
		return x, err
	}
	if scan := complete(t, s, root.ID, "filename-dates-first"); scan.State != "completed" || scan.Cataloged != int64(len(cases)) {
		t.Fatal("filename scan failed", scan)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, err := store.ObservedPath(ctx, root.ID, tc.name)
			if err != nil {
				t.Fatal(err)
			}
			representation, err := store.Representation(ctx, file.RepresentationID)
			if err != nil {
				t.Fatal(err)
			}
			subject := catalog.Subject{Photo: file.PhotoID, Version: &representation.VersionID, Representation: &representation.ID}
			date, err := store.EffectiveDate(ctx, subject)
			if err != nil || date.Local != tc.local || date.Precision != tc.precision || date.SourceKind != tc.kind {
				t.Fatalf("scan date: %+v %v", date, err)
			}
			data, err := os.ReadFile(filepath.Join(directory, tc.name))
			if err != nil || !bytes.Equal(data, before[tc.name]) {
				t.Fatal("source bytes changed", err)
			}
		})
	}
	if scan := complete(t, s, root.ID, "filename-dates-repeat"); scan.State != "completed" || scan.Unchanged != int64(len(cases)) {
		t.Fatal("incremental filename scan failed", scan)
	}
}
