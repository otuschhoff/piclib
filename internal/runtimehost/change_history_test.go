package runtimehost

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestChangeHistoryHTTPAcrossEditorSessions(t *testing.T) {
	h, store, owner, _, original, file := productionMediaHost(t)
	setupOwner(t, owner)
	passwordLogin(t, owner, testPassword)
	createNamed(t, owner, "editorhistory", "editor")
	createNamed(t, owner, "viewerhistory", "viewer")
	editor := clientFor(t, h.browser.url)
	reopened := clientFor(t, h.browser.url)
	viewer := clientFor(t, h.browser.url)
	namedLogin(t, editor, "editorhistory")
	namedLogin(t, reopened, "editorhistory")
	namedLogin(t, viewer, "viewerhistory")
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := store.ObservedFile(context.Background(), catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	photo := string(observed.PhotoID)
	tag := decodeResponse[TagDTO](t, editor.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "Vacation"}), 200))
	read := func() TagSelectionDTO {
		return decodeResponse[TagSelectionDTO](t, reopened.call("GET", "/api/v1/library/photos/"+photo+"/tags?limit=100", "", 200))
	}
	apply := TagMutationCommand{TagID: tag.ID, ExpectedTagRevision: tag.Revision, Action: "add",
		Photos: []TagPhotoCommand{{PhotoID: photo, ExpectedRevision: read().Photos[0].Revision}}}
	m := decodeResponse[TagMutationDTO](t, editor.call("POST", "/api/v1/tags/mutate", jsonCommand(t, apply), 200))
	apply.Action, apply.ExpectedTagRevision, apply.Photos[0].ExpectedRevision = "remove", m.Tag.Revision, m.Outcomes[0].Revision
	editor.call("POST", "/api/v1/tags/mutate", jsonCommand(t, apply), 200).Body.Close()
	const path = "/api/v1/library/changes"
	const stackPath = path + "/stack"
	viewer.call("GET", path, "", 403).Body.Close()
	viewer.call("POST", path, "{}", 403).Body.Close()
	viewer.call("GET", stackPath, "", 403).Body.Close()
	timelineURL := "/api/v1/library/photos/" + photo + "/history"
	page := decodeResponse[catalog.PhotoHistory](t, viewer.call("GET", timelineURL, "", 200))
	if len(page.Events) != 2 || page.Events[0].Actor != "editorhistory" || page.Events[0].Before != "Assigned" || page.Events[0].After != "Not assigned" {
		t.Fatalf("unexpected photo history: %+v", page)
	}
	viewer.call("POST", timelineURL, "{}", 400).Body.Close()
	type stackStatus struct {
		Version string `json:"version"`
		Undo    string `json:"undo"`
		Redo    string `json:"redo"`
	}
	readStack := func() stackStatus {
		return decodeResponse[stackStatus](t, reopened.call("GET", stackPath, "", 200))
	}
	stack := readStack()
	if stack.Version == "" || stack.Undo == "" || stack.Redo != "" {
		t.Fatalf("unexpected undo stack: %+v", stack)
	}
	for _, step := range []struct {
		direction string
		count     int
	}{{"undo", 1}, {"redo", 0}} {
		cmd := jsonCommand(t, map[string]string{"version": stack.Version, "direction": step.direction})
		receipt := decodeResponse[catalog.CatalogReplay](t, reopened.call("POST", stackPath, cmd, 200))
		if receipt.Changed != 1 || receipt.Skipped != 0 || len(read().Tags) != step.count {
			t.Fatalf("unexpected stack %s: %+v", step.direction, receipt)
		}
		reopened.call("POST", stackPath, cmd, 409).Body.Close()
		stack = readStack()
	}
	page = decodeResponse[catalog.PhotoHistory](t, viewer.call("GET", timelineURL, "", 200))
	if len(page.Events) != 4 || page.Events[0].Direction != "redo" || page.Events[1].Direction != "undo" {
		t.Fatalf("missing replay events: %+v", page)
	}
	for _, step := range []struct {
		direction string
		count     int
	}{{"undo", 1}, {"redo", 0}} {
		list := decodeResponse[catalog.CatalogChanges](t, reopened.call("GET", path+"?kind=label&photo="+photo+"&target="+tag.ID, "", 200))
		if len(list.Changes) != 2 || list.Changes[0].Direction != step.direction {
			t.Fatalf("unexpected history: %+v", list)
		}
		row := list.Changes[0]
		command := jsonCommand(t, map[string]string{"id": row.ID, "version": row.Version, "direction": step.direction})
		receipt := decodeResponse[catalog.CatalogReplay](t, reopened.call("POST", path, command, 200))
		if receipt.Changed != 1 || receipt.Skipped != 0 || len(read().Tags) != step.count {
			t.Fatalf("unexpected %s receipt: %+v", step.direction, receipt)
		}
		reopened.call("POST", path, command, 409).Body.Close()
	}
	after, err := os.ReadFile(original)
	if err != nil || !slices.Equal(before, after) {
		t.Fatalf("source photo changed: %v", err)
	}
}
