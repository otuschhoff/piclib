package runtimehost

import (
	"net/url"
	"reflect"
	"strconv"
	"testing"
)

func TestSidebarPlaces(t *testing.T) {
	h, store, owner, _, _, _ := productionMediaHost(t)
	setupOwner(t, owner)
	namedLogin(t, owner, "owner")
	createNamed(t, owner, "placeviewer", "viewer")
	viewer := clientFor(t, h.browser.url)
	namedLogin(t, viewer, "placeviewer")

	const library = "/api/v1/library"
	policy := decodeResponse[LibraryInfo](t, owner.call("GET", library, "", 200)).Revision
	// Exercise IDs whose public base-32 tokens differ from their SQLite integers.
	for range 41 {
		if _, err := store.CreatePhoto(t.Context(), "photo without location"); err != nil {
			t.Fatal(err)
		}
	}
	add := func(label string, location MetadataLocation) (string, MetadataResult) {
		t.Helper()
		p, err := store.CreatePhoto(t.Context(), label)
		if err != nil {
			t.Fatal(err)
		}
		path := library + "/photos/" + string(p.ID) + "/metadata"
		result := decodeResponse[MetadataResult](t, owner.call("POST", path, encoded(t, MetadataCommand{
			ExpectedRevision: strconv.FormatInt(p.Revision, 10), ExpectedPolicyRevision: policy,
			Location: &location,
		}), 200))
		return string(p.ID), result
	}
	gps := MetadataLocation{Latitude: new(48.85341), Longitude: new(2.3488), Place: "Flat"}
	paris, _ := add("gps only", gps)
	gps.City = "  Corrected City  "
	corrected, correctedResult := add("manual city over GPS", gps)
	if correctedResult.Location == nil || correctedResult.Location.City != "Corrected City" {
		t.Fatalf("manual correction did not round-trip: %+v", correctedResult.Location)
	}
	unlocated, result := add("manual only", MetadataLocation{Country: "Spain", City: "Madrid", Place: "Beach"})
	if result.Location == nil || result.Location.Latitude != nil || result.Location.Longitude != nil ||
		result.Location.Country != "Spain" || result.Location.City != "Madrid" {
		t.Fatalf("label-only location did not round-trip: %+v", result.Location)
	}
	secret, secretResult := add("private only", MetadataLocation{Country: "Secret Country", City: "Secret City", Place: "Secret Place"})
	owner.call("POST", library+"/photos/privacy", encoded(t, map[string]any{
		"private": true, "photos": []PhotoPrivacyRevisionDTO{{ID: secret, Revision: secretResult.Revision}},
	}), 200).Body.Close()

	assertChoices := func(client *testClient, filter url.Values, want PlaceChoicesDTO) {
		t.Helper()
		got := decodeResponse[PlaceChoicesDTO](t, client.call("GET", library+"/places?"+filter.Encode(), "", 200))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("choices for %v = %+v, want %+v", filter, got, want)
		}
	}
	assertChoices(owner, url.Values{"country": {"Secret Country"}}, PlaceChoicesDTO{
		Countries: []string{"France", "Secret Country", "Spain"}, Cities: []string{"Secret City"}, Places: []string{"Secret Place"},
	})
	assertChoices(viewer, nil, PlaceChoicesDTO{
		Countries: []string{"France", "Spain"}, Cities: []string{"Corrected City", "Madrid", "Paris"}, Places: []string{"Beach", "Flat"},
	})
	assertChoices(viewer, url.Values{"country": {"France"}, "city": {"Paris"}}, PlaceChoicesDTO{
		Countries: []string{"France", "Spain"}, Cities: []string{"Corrected City", "Paris"}, Places: []string{"Flat"},
	})
	assertChoices(viewer, url.Values{"country": {"Secret Country"}}, PlaceChoicesDTO{
		Countries: []string{"France", "Spain"}, Cities: []string{}, Places: []string{},
	})

	for _, tt := range []struct {
		name, query string
		total       int64
		id          string
	}{
		{name: "inferred country and city", query: "country=France&city=Paris&placeName=Flat&limit=1", total: 1, id: paris},
		{name: "manual city", query: "city=Corrected+City", total: 1, id: corrected},
		{name: "manual labels without GPS", query: "placeName=Beach&noLocation=true", total: 1, id: unlocated},
		{name: "authoritative total and offset", query: "country=France&at=1&limit=1&sort=added&direction=asc", total: 2, id: corrected},
		{name: "case sensitive", query: "country=france"},
		{name: "no partial match", query: "placeName=Fla"},
		{name: "incompatible selection", query: "city=Paris&placeName=Beach"},
		{name: "private photos excluded", query: "placeName=Secret+Place"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := decodeResponse[BrowseResult](t, viewer.call("GET", library+"/browse?"+tt.query, "", 200))
			if got.Total != tt.total {
				t.Fatalf("got total %d, want %d", got.Total, tt.total)
			}
			if tt.id == "" && len(got.Items) != 0 || tt.id != "" && (len(got.Items) != 1 || got.Items[0].ID != tt.id) {
				t.Fatalf("unexpected items: %+v", got.Items)
			}
		})
	}
	viewer.call("GET", library+"/places?country=France&country=Spain", "", 400).Body.Close()
	viewer.call("GET", library+"/places?placeName=Flat", "", 400).Body.Close()
	owner.call("POST", library+"/photos/"+unlocated+"/metadata", encoded(t, MetadataCommand{
		ExpectedRevision: result.Revision, ExpectedPolicyRevision: policy,
		Location: &MetadataLocation{Latitude: new(0.0), Country: "Spain"},
	}), 400).Body.Close()
	empty := clientFor(t, h.browser.url)
	empty.call("GET", library+"/places", "", 401).Body.Close()

	group := decodeResponse[ViewGroupsDTO](t, viewer.call("GET", library+"/browse?groups=timeline&placeName=Beach", "", 200))
	if len(group.Groups) != 1 || group.Groups[0].Count != 1 {
		t.Fatalf("place filter did not scope grouped browse: %+v", group)
	}
}
