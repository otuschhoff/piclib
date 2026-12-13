package runtimehost

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestBrowseUnifiedFiltersHTTPValidationAndCombinations(t *testing.T) {
	_, store, c, _, _, _ := productionMediaHost(t)
	for _, entry := range []struct {
		name, query string
	}{
		{"duplicate name", "name=a&name=b"},
		{"empty name", "name="},
		{"nul name", "name=%00"},
		{"invalid date", "dateFrom=2023-02-29"},
		{"invalid end", "dateTo=2024-02-30"},
		{"empty date", "dateFrom="},
		{"reversed dates", "dateFrom=2024-01-02&dateTo=2024-01-01"},
		{"datetime", "dateFrom=2024-01-01T00:00:00Z"},
		{"duplicate start", "dateFrom=2024-01-01&dateFrom=2024-01-02"},
		{"incomplete radius", "near=0,0"},
		{"extra radius element", "near=0,0,1,1"},
		{"bad coordinate", "near=word,0,1"},
		{"nan latitude", "near=NaN,0,1"},
		{"infinite longitude", "near=0,Inf,1"},
		{"infinite radius", "near=0,0,Inf"},
		{"zero radius", "near=0,0,0"},
		{"negative radius", "near=0,0,-1"},
		{"excess radius", "near=0,0,21000"},
		{"excess latitude", "near=91,0,1"},
		{"excess longitude", "near=0,181,1"},
		{"no location conflict", "near=0,0,1&noLocation=true"},
		{"duplicate radius", "near=0,0,1&near=0,0,2"},
		{"empty album set", "albumAll="},
		{"noncanonical album", "albumAny=01"},
		{"duplicate album", "albumAll=1,1"},
		{"trailing album comma", "albumAny=1,"},
		{"empty person set", "personAll="},
		{"bad person", "personAny=1"},
		{"noncanonical person", "personAll=AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA"},
		{"duplicate person", "personAny=aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa,aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},
		{"excess album set", "albumAny=" + strings.Repeat("1,", 100) + "1"},
		{"excess person set", "personAny=" + strings.Repeat("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa,", 100) + "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},
	} {
		t.Run(entry.name, func(t *testing.T) {
			c.call("GET", "/api/v1/library/browse?"+entry.query, "", 400).Body.Close()
		})
	}
	page := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse", "", 200))
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
	id := catalog.ID(page.Items[0].ID)
	for _, entry := range []struct{ field, value string }{
		{"capture_date", `{"original":"fixture","local":"2024-02-29T23:59:59.999999999","precision":"subsecond","offsetMinutes":0}`},
		{"location", `{"latitude":0,"longitude":179.9,"place":"Saved dateline"}`},
	} {
		photo, err := store.Photo(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.PutMetadata(t.Context(), photo.Revision, catalog.Metadata{Subject: catalog.Subject{Photo: id},
			Field: entry.field, Value: json.RawMessage(entry.value), SourceKind: "embedded", SourceRef: "fixture", SourceRevision: "1", Accepted: true}); err != nil {
			t.Fatal(err)
		}
	}
	album, err := store.SaveAlbum(t.Context(), catalog.Album{Kind: "manual", Name: "Selected album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EditAlbumMembers(t.Context(), album.ID, album.Revision, []catalog.ID{id}, "add"); err != nil {
		t.Fatal(err)
	}
	folder, err := store.SaveAlbum(t.Context(), catalog.Album{Kind: "folder", Name: "No folder membership"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.call("GET", "/api/v1/library/browse?albumAll=999999", "", 404).Body.Close()
	c.call("GET", "/api/v1/library/browse?albumAny="+string(folder.ID), "", 400).Body.Close()
	values := url.Values{
		"name": {"PHOTO"}, "dateFrom": {"2024-02-29"}, "dateTo": {"2024-02-29"}, "near": {"0,-179.9,30"},
		"albumAll": {string(album.ID)}, "albumAny": {string(album.ID)}, "coalesce": {"true"},
	}
	page = decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != string(id) {
		t.Fatal("combined filters changed result", page)
	}
	values.Set("groups", "places")
	groups := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if len(groups.Groups) != 1 || groups.Groups[0].Count != 1 {
		t.Fatal("group count differs from grid", groups)
	}
	values.Del("groups")
	values.Set("personAny", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	page = decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if page.Total != 0 {
		t.Fatal("person filter ignored", page)
	}
}
