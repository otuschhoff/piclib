package catalog

import (
	"fmt"
	"strings"
	"testing"
)

func TestSavedPlacesBoundedDistinctAndPrivacyScoped(t *testing.T) {
	s, _ := testStore(t)
	for i := 0; i < 24; i++ {
		p, err := s.CreatePhoto(t.Context(), fmt.Sprintf("place %d", i))
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "location", fmt.Sprintf(`{"latitude":%d,"longitude":%d,"place":"Saved destination %02d"}`, i, i, i), "camera")
	}
	for _, entry := range []struct {
		name, location string
		private        bool
	}{
		{"duplicate", `{"latitude":0,"longitude":0,"place":"Saved destination 00"}`, false},
		{"same label different location", `{"latitude":0,"longitude":1,"place":"Saved destination 00"}`, false},
		{"private", `{"latitude":1,"longitude":1,"place":"Confidential destination"}`, true},
		{"unlocated", `{"latitude":null,"longitude":null,"place":"Unlocated destination"}`, false},
	} {
		p, err := s.CreatePhoto(t.Context(), entry.name)
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "location", entry.location, "camera")
		if entry.private {
			p, err = s.Photo(t.Context(), p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.SetPhotoPrivacy(t.Context(), []PhotoPrivacyRevision{{p.ID, p.Revision}}, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	places, err := s.SavedPlaces(t.Context(), "destination")
	if err != nil || len(places) != 20 {
		t.Fatal("lookup not bounded", places, err)
	}
	places, err = s.SavedPlaces(t.Context(), "  saved destination 00  ")
	if err != nil || len(places) != 2 || places[0].Longitude != 0 || places[1].Longitude != 1 {
		t.Fatal("distinct labels and coordinates", places, err)
	}
	places, err = s.SavedPlaces(t.Context(), "confidential")
	if err != nil || len(places) != 1 {
		t.Fatal("owner lost private place", places, err)
	}
	reader := testPrincipal(t, s, "placesreader", "viewer")
	places, err = s.SavedPlaces(privacyContext(reader, ReadLibrary), "confidential")
	if err != nil || len(places) != 0 {
		t.Fatal("private saved place leaked", places, err)
	}
	places, err = s.SavedPlaces(t.Context(), "unlocated")
	if err != nil || len(places) != 0 {
		t.Fatal("invalid location invented", places, err)
	}
	for _, query := range []string{"", " ", "\x00", strings.Repeat("x", 257), string([]byte{0xff})} {
		if _, err := s.SavedPlaces(t.Context(), query); err == nil {
			t.Fatal("invalid query accepted", query)
		}
	}
}
