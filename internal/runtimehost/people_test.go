package runtimehost

import (
	"net/url"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestPeopleListSearchPaginationAndValidationHTTP(t *testing.T) {
	_, store, client := productionHost(t)
	for range 105 {
		if _, err := store.SavePerson(t.Context(), "", "HTTP Needle", "create", 0); err != nil {
			t.Fatal(err)
		}
	}
	first := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list", "", 200))
	if len(first.People) != 100 || !first.More {
		t.Fatal("unfiltered first page", len(first.People), first.More)
	}
	cursor := first.People[99].ID
	second := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list?after="+cursor, "", 200))
	if len(second.People) != 5 || second.More || second.People[0].ID <= cursor {
		t.Fatal("unfiltered continuation", second)
	}
	target := second.People[4]
	client.call("POST", "/api/v1/people/edit", encoded(t, PeopleCommand{Action: "rename", ID: target.ID, Name: `Special %_\`, ExpectedRevision: target.Revision}), 200).Body.Close()
	found := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list?q="+url.QueryEscape(`  SPECIAL %_\  `), "", 200))
	if len(found.People) != 1 || found.People[0].ID != target.ID || found.More {
		t.Fatal("search did not find literal name beyond first page", found)
	}
	filtered := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list?q=needle", "", 200))
	if len(filtered.People) != 100 || !filtered.More {
		t.Fatal("filtered first page", len(filtered.People), filtered.More)
	}
	last := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list?q=needle&after="+filtered.People[99].ID, "", 200))
	if len(last.People) != 4 || last.More {
		t.Fatal("filtered continuation", last)
	}
	for _, p := range last.People {
		if p.ID <= filtered.People[99].ID || !strings.Contains(p.Name, "Needle") {
			t.Fatal("invalid filtered cursor continuation", p)
		}
	}
	for _, query := range []string{"?q=", "?q=+++"} {
		out := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list"+query, "", 200))
		if len(out.People) != 100 || !out.More || out.People[0].ID != first.People[0].ID {
			t.Fatal("blank search changed existing listing", query, out.More)
		}
	}
	for _, test := range []struct{ name, query string }{
		{"unknown parameter", "?unknown=1"},
		{"unknown alongside query", "?q=a&unknown=1"},
		{"duplicate query", "?q=a&q=b"},
		{"duplicate cursor", "?after=&after="},
		{"malformed encoding", "?q=%ZZ"},
		{"malformed separator", "?q=a;b"},
		{"invalid cursor", "?after=not-an-id"},
		{"invalid cursor with query", "?q=needle&after=not-an-id"},
		{"noncanonical cursor", "?after=" + strings.ReplaceAll(cursor, "-", "")},
		{"long query", "?q=" + strings.Repeat("x", 257)},
		{"invalid UTF8", "?q=%FF"},
		{"nul", "?q=%00"},
		{"control", "?q=%0A"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client.call("GET", "/api/v1/people/list"+test.query, "", 400).Body.Close()
		})
	}
	client.call("GET", "/api/v1/people/list?q="+url.QueryEscape(strings.Repeat("é", 128)), "", 200).Body.Close()
	anonymous := clientFor(t, client.base)
	anonymous.call("GET", "/api/v1/people/list?q=special", "", 401).Body.Close()
}

func TestPeopleListSearchPrivacyHTTP(t *testing.T) {
	h, store, owner, _, _, file := productionMediaHost(t)
	setupOwner(t, owner)
	namedLogin(t, owner, "owner")
	createNamed(t, owner, "peoplesearchviewer", "viewer")
	createNamed(t, owner, "peoplesearcheditor", "editor")
	if _, err := store.SavePerson(t.Context(), "", "Private Needle", "create", 0); err != nil {
		t.Fatal(err)
	}
	people, _, err := store.People(t.Context(), "", "Private Needle")
	if err != nil || len(people) != 1 {
		t.Fatal(people, err)
	}
	person := people[0]
	observed, err := store.ObservedFile(t.Context(), catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveFace(t.Context(), catalog.FaceInput{Face: catalog.Face{Representation: observed.RepresentationID, File: observed.ID, SourceRevision: file.SourceRevision, Person: person.ID, State: "confirmed", Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .2}, Basis: "upright_full", Provenance: `{}`}}, "save"); err != nil {
		t.Fatal(err)
	}
	photo, err := store.Photo(t.Context(), observed.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetPhotoPrivacy(t.Context(), []catalog.PhotoPrivacyRevision{{ID: photo.ID, Revision: photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"viewer", "editor"} {
		t.Run(role, func(t *testing.T) {
			client := clientFor(t, h.browser.url)
			namedLogin(t, client, "peoplesearch"+role)
			for _, query := range []string{"needle", "Private Needle"} {
				out := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list?q="+url.QueryEscape(query), "", 200))
				if len(out.People) != 0 || out.More {
					t.Fatal("private-only person leaked through search", out)
				}
			}
		})
	}
	out := decodeResponse[PeopleDTO](t, owner.call("GET", "/api/v1/people/list?q=needle", "", 200))
	if len(out.People) != 1 || out.People[0].ID != person.ID || out.People[0].Count != 1 || out.More {
		t.Fatal("owner search lost private identity/count", out)
	}
}
