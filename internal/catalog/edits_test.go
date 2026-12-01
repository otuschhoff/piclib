package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"testing"
)

func TestMetadataUsesSameBackedFallbackAsBrowse(t *testing.T) {
	store, _ := testStore(t)
	photo, version, representation, _, _ := testGraph(t, store)
	ctx := context.Background()
	date, _ := json.Marshal(DateInput{Original: "2024", Local: "2024", Precision: "year"})
	putTestMetadata(t, store, Metadata{Subject: Subject{Photo: photo.ID, Version: &version.ID, Representation: &representation.ID}, Field: "capture_date", Value: date, SourceKind: "embedded", SourceRef: "backed", SourceRevision: "1", Accepted: true})
	current, err := store.Photo(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	unbacked, err := store.AddVersion(ctx, photo.ID, current.Revision, 2, "unbacked preferred")
	if err != nil {
		t.Fatal(err)
	}
	date, _ = json.Marshal(DateInput{Original: "2030", Local: "2030", Precision: "year"})
	putTestMetadata(t, store, Metadata{Subject: Subject{Photo: photo.ID, Version: &unbacked.ID}, Field: "capture_date", Value: date, SourceKind: "embedded", SourceRef: "unbacked", SourceRevision: "1", Accepted: true})
	current, err = store.Photo(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetPreferredVersion(ctx, photo.ID, unbacked.ID, current.Revision); err != nil {
		t.Fatal(err)
	}
	view, err := store.PhotoMetadata(ctx, photo.ID)
	if err != nil || view.Fields[1].Date == nil || view.Fields[1].Date.Local != "2024" {
		t.Fatalf("metadata source differs from browse fallback %+v %v", view, err)
	}
	page, err := store.Browse(ctx, BrowseQuery{Sort: "added", Direction: "asc", Limit: 10})
	if err != nil || page.Items[0].CaptureDate != view.Fields[1].Date.Local {
		t.Fatalf("browse differs %+v %v", page, err)
	}
}

func TestMetadataConflictResolutionHistoryRestartAndConcurrentCAS(t *testing.T) {
	store, root := testStore(t)
	photo, version, representation, _, _ := testGraph(t, store)
	ctx := context.Background()
	for _, value := range []struct{ ref, date string }{{"source-a", "2024-01-01"}, {"source-b", "2025-01-01"}} {
		data, _ := json.Marshal(DateInput{Original: value.date, Local: value.date, Precision: "day"})
		putTestMetadata(t, store, Metadata{Subject: Subject{Photo: photo.ID, Version: &version.ID, Representation: &representation.ID}, Field: "capture_date", Value: data, SourceKind: "embedded", SourceRef: value.ref, SourceRevision: "1", Accepted: true})
	}
	view, err := store.PhotoMetadata(ctx, photo.ID)
	if err != nil || len(view.Fields[1].Selection.Conflicts) != 2 || view.Fields[1].Date != nil {
		t.Fatalf("conflict flattened %+v %v", view, err)
	}
	page, err := store.Browse(ctx, BrowseQuery{Sort: "date", Direction: "asc", Limit: 10})
	if err != nil || page.Items[0].CaptureDate != "" {
		t.Fatalf("browse chose conflict %+v %v", page, err)
	}
	date := DateInput{Original: "2026", Local: "2026", Precision: "year"}
	if err := store.EditMetadata(ctx, photo.ID, view.Photo.Revision, MetadataEdit{Date: &date}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, text := range []string{"first", "second"} {
		wg.Go(func() {
			results <- store.EditMetadata(ctx, photo.ID, view.Photo.Revision+1, MetadataEdit{Description: &text})
		})
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("CAS allowed concurrent overwrite")
	}
	for i := 0; i < 22; i++ {
		view, err = store.PhotoMetadata(ctx, photo.ID)
		if err != nil {
			t.Fatal(err)
		}
		rating := i % 6
		if err := store.EditMetadata(ctx, photo.ID, view.Photo.Revision, MetadataEdit{Rating: &rating}); err != nil {
			t.Fatal(err)
		}
	}
	view, err = store.PhotoMetadata(ctx, photo.ID)
	if err != nil || !view.Fields[3].HistoryMore || len(view.Fields[3].History) != 20 || view.Fields[1].Date == nil || view.Fields[1].Date.Local != "2026" {
		t.Fatalf("history/override %+v %v", view, err)
	}
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTimezone(ctx, info.Revision, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	text := "stale policy"
	if err := store.EditMetadata(ctx, photo.ID, view.Photo.Revision, MetadataEdit{ExpectedPolicyRevision: info.Revision, Description: &text}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale policy accepted %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := reopened.PhotoMetadata(ctx, photo.ID)
	if err != nil || persisted.Photo.Description != view.Photo.Description || !persisted.Fields[3].HistoryMore || persisted.Fields[1].Date == nil || persisted.Fields[1].Date.Local != "2026" {
		t.Fatalf("restart lost edits %+v %v", persisted, err)
	}
}

func TestAtomicMetadataOverridesResetProvenanceAndConflicts(t *testing.T) {
	store, _ := testStore(t)
	photo, version, representation, _, _ := testGraph(t, store)
	ctx := context.Background()
	date := DateInput{Original: "2024:01:01 00:30:00", Local: "2024-01-01T00:30:00", Precision: "second"}
	data, _ := json.Marshal(date)
	putTestMetadata(t, store, Metadata{Subject: Subject{Photo: photo.ID, Version: &version.ID, Representation: &representation.ID}, Field: "capture_date", Value: data, SourceKind: "embedded", SourceRef: "file:1", SourceRevision: "1", Accepted: true})
	view, err := store.PhotoMetadata(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}

	if view.Fields[1].Date == nil || !view.Fields[1].Date.AssumedUTC {
		t.Fatalf("source date unavailable: %+v", view.Fields[1])
	}
	description := "Updated description"
	tags := []string{"Family", " Travel "}
	rating := 4
	offset := 120
	date.OffsetMinutes = &offset
	edit := MetadataEdit{Description: &description, Date: &date, Tags: &tags, Rating: &rating, Location: &Location{Latitude: new(0.0), Longitude: new(0.0)}}
	if err := store.EditMetadata(ctx, photo.ID, view.Photo.Revision, edit); err != nil {
		t.Fatal(err)
	}
	if err := store.EditMetadata(ctx, photo.ID, view.Photo.Revision, edit); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale edit accepted: %v", err)
	}
	edited, err := store.PhotoMetadata(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if edited.Photo.Description != description || edited.Photo.Revision != view.Photo.Revision+1 || edited.Fields[1].Date == nil || *edited.Fields[1].Date.UTC != "2023-12-31T22:30:00Z" || edited.Fields[1].Selection.Value.SourceKind != "user" {
		t.Fatalf("atomic override: %+v", edited)
	}
	if string(edited.Fields[2].Selection.Value.Value) != `["Family","Travel"]` || string(edited.Fields[4].Selection.Value.Value) != `{"latitude":0,"longitude":0}` {
		t.Fatal("tag normalization or zero coordinates lost")
	}
	if len(edited.Fields[1].History) != 2 {
		t.Fatal("source provenance lost")
	}
	if err := store.EditMetadata(ctx, photo.ID, edited.Photo.Revision, MetadataEdit{Clear: []string{"capture_date", "location"}}); err != nil {
		t.Fatal(err)
	}
	reset, err := store.PhotoMetadata(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reset.Fields[1].Date == nil || !reset.Fields[1].Date.AssumedUTC || reset.Fields[4].Selection.Value != nil || len(reset.Fields[1].History) != 3 {
		t.Fatalf("override reset lost source/history: %+v", reset)
	}
}

func TestMetadataEditValidationRollsBackAllFields(t *testing.T) {
	store, _ := testStore(t)
	photo, _, _, _, _ := testGraph(t, store)
	ctx := context.Background()
	validDescription := "must not partially commit"
	badRating := 6
	duplicate := []string{"Tag", "tag"}
	nan := math.NaN()
	for _, input := range []MetadataEdit{
		{},
		{Description: &validDescription, Rating: &badRating},
		{Tags: &duplicate},
		{Location: &Location{Latitude: &nan, Longitude: new(0.0)}},
		{Location: &Location{Latitude: new(91.0), Longitude: new(0.0)}},
		{Clear: []string{"description"}},
		{Clear: []string{"rating", "rating"}},
		{Rating: &badRating, Clear: []string{"rating"}},
		{Date: &DateInput{Original: "bad", Local: "2024-02-31", Precision: "day"}},
		{Date: &DateInput{Original: "ambiguous", Local: "2024-11-03T01:30", Precision: "minute", Zone: "America/New_York"}},
	} {
		before, err := store.Photo(ctx, photo.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.EditMetadata(ctx, photo.ID, before.Revision, input); err == nil {
			t.Fatalf("invalid edit accepted: %+v", input)
		}
		after, err := store.Photo(ctx, photo.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Revision != before.Revision || after.Description != before.Description {
			t.Fatal("invalid batch partially committed")
		}
	}
}
