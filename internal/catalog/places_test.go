package catalog

import (
	"slices"
	"testing"
)

func TestPlacesUseSelectedLocation(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	photo, err := s.CreatePhoto(ctx, "place source selection")
	if err != nil {
		t.Fatal(err)
	}
	assertCountries := func(want ...string) {
		t.Helper()
		choices, err := s.PlaceChoices(ctx, PlaceFilter{})
		if err != nil || !slices.Equal(choices.Countries, want) {
			t.Fatalf("countries = %q, err = %v; want %q", choices.Countries, err, want)
		}
	}
	edit := func(input MetadataEdit) {
		t.Helper()
		current, err := s.Photo(ctx, photo.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.EditMetadata(ctx, photo.ID, current.Revision, input); err != nil {
			t.Fatal(err)
		}
	}
	putViewMetadata(t, s, photo.ID, "location", `{"latitude":48.85341,"longitude":2.3488}`, "camera")
	assertCountries("France")
	edit(MetadataEdit{Location: &Location{Country: "New label", Place: "Studio"}})
	assertCountries("New label")
	edit(MetadataEdit{Clear: []string{"location"}})
	assertCountries("France")
	putViewMetadata(t, s, photo.ID, "location", `{"latitude":0,"longitude":0}`, "competing-camera")
	assertCountries()
}
