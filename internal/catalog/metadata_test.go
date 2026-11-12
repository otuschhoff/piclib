package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func putTestMetadata(t *testing.T, store *Store, metadata Metadata) int64 {
	t.Helper()
	photo, err := store.Photo(context.Background(), metadata.Subject.Photo)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.PutMetadata(context.Background(), photo.Revision, metadata)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestProvenanceAuthorityConflictsAndHistory(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	photo, version, representation, _, _ := testGraph(t, store)
	subject := Subject{Photo: photo.ID, Version: &version.ID, Representation: &representation.ID}
	for _, source := range []string{"filesystem", "inferred", "embedded", "source_catalog", "sidecar", "user"} {
		id := putTestMetadata(t, store, Metadata{Subject: subject, Field: "caption", Value: json.RawMessage(`"` + source + `"`), SourceKind: source, SourceRef: source, SourceRevision: "1", Accepted: true})
		selection, err := store.EffectiveMetadata(ctx, subject, "caption")
		if err != nil || selection.Value == nil || selection.Value.ID != id {
			t.Fatalf("authority precedence failed for %s: %+v %v", source, selection, err)
		}
	}
	external := Metadata{Subject: subject, Field: "caption", Value: json.RawMessage(`"external change"`), SourceKind: "embedded", SourceRef: "embedded", SourceRevision: "2", Accepted: true}
	putTestMetadata(t, store, external)
	effective, err := store.EffectiveMetadata(ctx, subject, "caption")
	if err != nil || string(effective.Value.Value) != `"user"` {
		t.Fatalf("external extraction overwrote user edit: %+v %v", effective, err)
	}
	values, err := store.MetadataValues(ctx, subject, "caption")
	if err != nil || len(values) != 7 || values[0].CreatedAt == "" {
		t.Fatalf("lost provenance history: %+v %v", values, err)
	}
	sidecar := Metadata{Subject: subject, Field: "rating", Value: json.RawMessage(`5`), SourceKind: "sidecar", SourceRef: "one.xmp", SourceRevision: "1", Accepted: true}
	putTestMetadata(t, store, sidecar)
	sidecar.Value, sidecar.SourceRevision, sidecar.Accepted = json.RawMessage(`3`), "2", false
	putTestMetadata(t, store, sidecar)
	effective, err = store.EffectiveMetadata(ctx, subject, "rating")
	if err != nil || string(effective.Value.Value) != "5" {
		t.Fatalf("unaccepted edit displaced accepted metadata: %+v %v", effective, err)
	}
	sidecar.SourceRef, sidecar.Accepted = "two.xmp", true
	putTestMetadata(t, store, sidecar)
	effective, err = store.EffectiveMetadata(ctx, subject, "rating")
	if !errors.Is(err, ErrMetadataConflict) || effective.Value != nil || len(effective.Conflicts) != 2 {
		t.Fatalf("competing accepted sidecars silently selected: %+v %v", effective, err)
	}
	override := Metadata{Subject: subject, Field: "rating", Value: json.RawMessage(`4`), SourceKind: "user", SourceRef: "piclib", SourceRevision: "edit-1", Accepted: true}
	putTestMetadata(t, store, override)
	effective, err = store.EffectiveMetadata(ctx, subject, "rating")
	if err != nil || string(effective.Value.Value) != "4" {
		t.Fatalf("user cannot resolve conflict: %+v %v", effective, err)
	}
	if _, err := store.EffectiveMetadata(ctx, Subject{Photo: photo.ID}, "caption"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subject scope leaked: %v", err)
	}
	for range 130 {
		putTestMetadata(t, store, override)
	}
	if _, err := store.MetadataValues(ctx, subject, "rating"); err == nil {
		t.Fatal("silently truncated history")
	}
	effective, err = store.EffectiveMetadata(ctx, subject, "rating")
	if err != nil || string(effective.Value.Value) != "4" {
		t.Fatalf("historical edits broke bounded current-value query: %+v %v", effective, err)
	}
}

func TestMetadataOwnershipValidationAndDatePolicyReprojection(t *testing.T) {
	ctx := context.Background()
	store, root := testStore(t)
	photo, version, representation, _, _ := testGraph(t, store)
	_, otherVersion, otherRepresentation, _, _ := testGraph(t, store)
	valid := Metadata{Subject: Subject{Photo: photo.ID}, Field: "caption", Value: json.RawMessage(`"text"`), SourceKind: "embedded", SourceRef: "IFD/caption", SourceRevision: "sha256:example", Accepted: true}
	for _, bad := range []func(*Metadata){
		func(value *Metadata) { value.Subject.Version = &otherVersion.ID },
		func(value *Metadata) { value.Subject.Representation = &representation.ID },
		func(value *Metadata) {
			value.Subject.Version, value.Subject.Representation = &version.ID, &otherRepresentation.ID
		},
		func(value *Metadata) { value.SourceKind = "invented" },
		func(value *Metadata) { value.SourceRef = "" },
		func(value *Metadata) { value.SourceRevision = "" },
		func(value *Metadata) { value.Value = json.RawMessage(`1 2`) },
		func(value *Metadata) { value.Value = json.RawMessage(`{`) },
		func(value *Metadata) { value.Value = json.RawMessage{'"', 0xff, '"'} },
		func(value *Metadata) {
			value.Field, value.Value = "capture_date", json.RawMessage(`{"original":"x","local":"2020","precision":"year","typo":1}`)
		},
		func(value *Metadata) { number := math.NaN(); value.Confidence = &number },
		func(value *Metadata) { number := 1.1; value.Confidence = &number },
	} {
		input := valid
		bad(&input)
		id, err := store.PutMetadata(ctx, 2, input)
		if err == nil || id != 0 {
			t.Fatalf("accepted invalid metadata/published rolled-back ID: %+v %d %v", input, id, err)
		}

	}
	after, err := store.Photo(ctx, photo.ID)
	if err != nil || after.Revision != 2 {
		t.Fatalf("metadata validation leaked revision: %+v %v", after, err)
	}
	if _, err := store.PutMetadata(ctx, 1, valid); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted stale metadata write")
	}
	date := DateInput{Original: "2024:07:01 12:30\x00  ", Local: "2024-07-01T12:30", Precision: "minute"}
	data, err := json.Marshal(date)
	if err != nil {
		t.Fatal(err)
	}
	input := valid
	input.Field, input.Value = "capture_date", data
	putTestMetadata(t, store, input)
	value, err := store.EffectiveDate(ctx, input.Subject)
	if err != nil || value.UTC == nil || *value.UTC != "2024-07-01T12:30:00Z" || !value.AssumedUTC {
		t.Fatalf("assumed UTC not explicit: %+v %v", value, err)
	}
	if err := store.SetTimezone(ctx, 1, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	value, err = store.EffectiveDate(ctx, input.Subject)
	if err != nil || *value.UTC != "2024-07-01T10:30:00Z" || value.AssumedUTC || value.Original != date.Original || value.Precision != "minute" {
		t.Fatalf("policy change corrupted raw timestamp: %+v %v", value, err)
	}
	history, err := store.MetadataValues(ctx, input.Subject, "capture_date")
	if err != nil || len(history) != 1 || string(history[0].Value) != string(mustCanonicalJSON(t, data)) {
		t.Fatalf("date reproject modified source metadata: %+v %v", history, err)
	}
	if err := store.SetTimezone(ctx, 2, "Local"); err == nil {
		t.Fatal("accepted host-dependent policy")
	}
	if err := store.SetTimezone(ctx, 1, "UTC"); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted stale library policy revision")
	}
	if err := store.SetTimezone(ctx, 2, "America/New_York"); err != nil {
		t.Fatal(err)
	}
	date = DateInput{Original: "2024:11:03 01:30", Local: "2024-11-03T01:30", Precision: "minute"}
	input.Value, err = json.Marshal(date)
	if err != nil {
		t.Fatal(err)
	}
	putTestMetadata(t, store, input)
	if _, err := store.EffectiveDate(ctx, input.Subject); !errors.Is(err, ErrAmbiguousTime) {
		t.Fatalf("stored ambiguous source date lost its uncertainty: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.EffectiveDate(ctx, input.Subject); !errors.Is(err, ErrAmbiguousTime) {
		t.Fatalf("restart changed source uncertainty/policy: %v", err)
	}
	history, err = reopened.MetadataValues(ctx, input.Subject, "capture_date")
	if err != nil || len(history) != 2 || history[0].SourceRevision != input.SourceRevision {
		t.Fatalf("restart lost metadata provenance/history: %+v %v", history, err)
	}
	if err := reopened.SetTimezone(ctx, 3, "UTC"); err != nil {
		t.Fatal(err)
	}
	value, err = reopened.EffectiveDate(ctx, input.Subject)
	if err != nil || value.SourceKind != "embedded" || value.SourceRef != input.SourceRef || value.SourceRevision != input.SourceRevision || value.PolicyRevision != 4 {
		t.Fatalf("effective date concealed its provenance: %+v %v", value, err)
	}
}

func mustCanonicalJSON(t *testing.T, data []byte) []byte {
	t.Helper()
	value, err := canonicalJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
