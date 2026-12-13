package runtimehost

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestNamedPlacesSharedWithEditors(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	createNamed(t, owner, "placeeditor", "editor")
	createNamed(t, owner, "placereader", "viewer")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	editor, reader := clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, editor, "placeeditor")
	namedLogin(t, reader, "placereader")
	const path = "/api/v1/maps/named-places"
	const add = `{"action":"add","label":" Studio ","latitude":48.2,"longitude":16.4}`
	reader.call("GET", path, "", 403).Body.Close()
	reader.call("POST", path, add, 403).Body.Close()
	editor.call("POST", path, `{"action":"add","label":"Studio","latitude":48.2}`, 400).Body.Close()
	editor.call("POST", path, add, 200).Body.Close()
	owner.call("POST", path, strings.Replace(add, "Studio", "studio", 1), 409).Body.Close()
	out := decodeResponse[PlaceSearchDTO](t, owner.call("GET", path, "", 200))
	if len(out.Results) != 1 || out.Results[0] != (PlaceResultDTO{"Studio", 48.2, 16.4}) {
		t.Fatalf("unexpected named places: %+v", out.Results)
	}
	onDisk, err := readNamedPlaces(h.root)
	if err != nil || len(onDisk) != 1 || onDisk[0] != out.Results[0] {
		t.Fatalf("saved preset not persisted: %+v, %v", onDisk, err)
	}
	const remove = `{"action":"remove","label":"Studio","latitude":48.2,"longitude":16.4}`
	owner.call("POST", path, strings.Replace(remove, "16.4", "16.5", 1), 409).Body.Close()
	owner.call("POST", path, remove, 200).Body.Close()
	out = decodeResponse[PlaceSearchDTO](t, editor.call("GET", path, "", 200))
	if len(out.Results) != 0 {
		t.Fatalf("removed preset still listed: %+v", out.Results)
	}
}

func TestMetadataDisplaysApproximateLocationWithoutWritingIt(t *testing.T) {
	_, store, owner := productionHost(t)
	setupOwner(t, owner)
	for _, test := range []struct {
		name, gps, want string
	}{
		{"coordinates only", `{"latitude":48.20849,"longitude":16.37208}`, "Near Vienna, Austria"},
		{"embedded city takes precedence", `{"latitude":48.20849,"longitude":16.37208,"city":"Original city"}`, ""},
		{"ocean falls back to coordinates", `{"latitude":0,"longitude":-150}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			photo, err := store.CreatePhoto(t.Context(), test.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.PutMetadata(t.Context(), photo.Revision, catalog.Metadata{
				Subject: catalog.Subject{Photo: photo.ID}, Field: "location", Value: json.RawMessage(test.gps),
				SourceKind: "embedded", SourceRef: "fixture", SourceRevision: "1", Accepted: true,
			}); err != nil {
				t.Fatal(err)
			}
			out := decodeResponse[MetadataResult](t, owner.call("GET", "/api/v1/library/photos/"+string(photo.ID)+"/metadata", "", 200))
			if out.ApproximateLocation != test.want || out.Location == nil || out.Location.Place != "" {
				t.Fatalf("unexpected location: %+v, approx %q", out.Location, out.ApproximateLocation)
			}
			if test.want != "" && (out.Location.City != "" || out.Location.Country != "") {
				t.Fatal("inferred labels replaced authoritative metadata")
			}
		})
	}
}
