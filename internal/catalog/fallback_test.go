package catalog

import (
	"context"
	"encoding/json"
	"testing"
)

func TestFilesystemDateFallbackIsExplicit(t *testing.T) {
	store, _ := testStore(t)
	photo, err := store.CreatePhoto(context.Background(), "only filesystem date known")
	if err != nil {
		t.Fatal(err)
	}
	date := DateInput{Original: "filesystem modification timestamp", Local: "2020-01-02T03:04:05", Precision: "second", OffsetMinutes: intPointer(0)}
	data, err := json.Marshal(date)
	if err != nil {
		t.Fatal(err)
	}
	putTestMetadata(t, store, Metadata{Subject: Subject{Photo: photo.ID}, Field: "capture_date", Value: data, SourceKind: "filesystem", SourceRef: "file:mtime", SourceRevision: "stat:1", Accepted: true})
	value, err := store.EffectiveDate(context.Background(), Subject{Photo: photo.ID})
	if err != nil || value.SourceKind != "filesystem" || value.SourceRef != "file:mtime" || value.PolicyRevision != 1 || value.AssumedUTC {
		t.Fatalf("filesystem timestamp masquerades as embedded capture time: %+v %v", value, err)
	}
}
