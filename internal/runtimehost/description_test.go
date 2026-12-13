package runtimehost

import (
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestPhotoDescriptionHTTPRolesVisibilityCSRFAndRevision(t *testing.T) {
	h, store, owner, _, _, file := productionMediaHost(t)
	setupOwner(t, owner)
	passwordLogin(t, owner, testPassword)
	createNamed(t, owner, "editorcaption", "editor")
	createNamed(t, owner, "viewercaption", "viewer")
	editor := clientFor(t, h.browser.url)
	viewer := clientFor(t, h.browser.url)
	namedLogin(t, editor, "editorcaption")
	namedLogin(t, viewer, "viewercaption")
	observed, err := store.ObservedFile(t.Context(), catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/library/photos/" + string(observed.PhotoID)
	path := base + "/description"
	anon := clientFor(t, h.browser.url)
	anon.call("GET", path, "", 401).Body.Close()
	anon.call("POST", path, "{}", 401).Body.Close()
	get := func(c *testClient) PhotoDescriptionDTO {
		t.Helper()
		return decodeResponse[PhotoDescriptionDTO](t, c.call("GET", path, "", 200))
	}
	first := get(viewer)
	source := "# Shared description\n\n**bold** and <span>label</span>"
	edit := jsonCommand(t, PhotoDescriptionEdit{Source: source, ExpectedRevision: first.Revision})
	csrf := viewer.session.CSRF
	viewer.session.CSRF = ""
	viewer.call("POST", path, edit, 403).Body.Close()
	viewer.session.CSRF = csrf
	viewer.call("POST", path, `{"expectedRevision":"1"}`, 400).Body.Close()
	viewer.call("POST", path, `{"expectedRevision":"1","source":"","rating":5}`, 400).Body.Close()
	viewer.call("POST", base+"/metadata", `{"rating":5}`, 403).Body.Close()
	changed := decodeResponse[PhotoDescriptionDTO](t, viewer.call("POST", path, edit, 200))
	if changed.Source != source || !strings.Contains(changed.HTML, "<strong>bold</strong>") ||
		strings.Contains(changed.HTML, "<span>") || changed.Revision == first.Revision {
		t.Fatalf("unexpected description: %+v", changed)
	}
	viewer.call("POST", path, edit, 409).Body.Close()
	if got := get(editor); got != changed {
		t.Fatalf("editor sees %+v, want %+v", got, changed)
	}
	editorPrincipal, err := store.PrincipalByName(t.Context(), "editorcaption")
	if err != nil {
		t.Fatal(err)
	}
	editorCtx := catalog.WithAuthority(t.Context(), catalog.Authority{
		Principal: editorPrincipal, Capability: catalog.EditLibrary,
	})
	photo, err := store.Photo(editorCtx, observed.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if photo.PreferredVersion == nil {
		t.Fatal("fixture has no preferred version")
	}
	if err := store.EditVersion(editorCtx, photo.ID, *photo.PreferredVersion, photo.Revision, "Renamed", false, nil); err != nil {
		t.Fatal(err)
	}
	latest := get(viewer)
	history := decodeResponse[catalog.PhotoHistory](t, viewer.call("GET", base+"/history", "", 200))
	if len(history.Events) != 2 || history.Events[0].CanRestore || !history.Events[1].CanRestore ||
		history.Events[1].Actor != "viewercaption" {
		t.Fatalf("unexpected restore availability: %+v", history)
	}
	restore := func(event, revision string) string {
		return jsonCommand(t, map[string]string{"id": event, "side": "before", "expectedRevision": revision})
	}
	viewer.call("POST", base+"/history", restore(history.Events[0].ID, latest.Revision), 403).Body.Close()
	viewer.call("POST", base+"/history", restore(history.Events[1].ID, changed.Revision), 409).Body.Close()
	restoreDescription := restore(history.Events[1].ID, latest.Revision)
	viewer.session.CSRF = ""
	viewer.call("POST", base+"/history", restoreDescription, 403).Body.Close()
	viewer.session.CSRF = csrf
	viewer.call("POST", base+"/history", restoreDescription, 200).Body.Close()
	restored := get(viewer)
	if restored.Source != first.Source || restored.HTML != first.HTML {
		t.Fatalf("viewer restore did not recover original: %+v", restored)
	}
	editorEdit := jsonCommand(t, PhotoDescriptionEdit{Source: "**Editor caption**", ExpectedRevision: restored.Revision})
	editor.call("POST", path, editorEdit, 200).Body.Close()
	current := get(viewer)
	clear := jsonCommand(t, PhotoDescriptionEdit{Source: "", ExpectedRevision: current.Revision})
	cleared := decodeResponse[PhotoDescriptionDTO](t, viewer.call("POST", path, clear, 200))
	if cleared.Source != "" || cleared.HTML != "" || cleared.Revision == current.Revision {
		t.Fatalf("description was not cleared: %+v", cleared)
	}
	photo, err = store.Photo(editorCtx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetPhotoPrivacy(t.Context(), []catalog.PhotoPrivacyRevision{
		{ID: photo.ID, Revision: photo.Revision},
	}, true); err != nil {
		t.Fatal(err)
	}
	private := get(owner)
	privateEdit := jsonCommand(t, PhotoDescriptionEdit{Source: "Owner-only text", ExpectedRevision: private.Revision})
	for _, nonOwner := range []*testClient{viewer, editor} {
		nonOwner.call("GET", path, "", 404).Body.Close()
		nonOwner.call("POST", path, privateEdit, 404).Body.Close()
		nonOwner.call("GET", base+"/history", "", 404).Body.Close()
		nonOwner.call("POST", base+"/history", restore(history.Events[1].ID, private.Revision), 404).Body.Close()
	}
	owner.call("POST", path, privateEdit, 200).Body.Close()
}
