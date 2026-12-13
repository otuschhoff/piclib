package runtimehost

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestProtectedTagAPIRevisionedSelectionCollisionAndViewerDenial(t *testing.T) {
	h, s, owner, _, original, file := productionMediaHost(t)
	setupOwner(t, owner)
	passwordLogin(t, owner, testPassword)
	editor := createNamed(t, owner, "tagger", "editor")
	createNamed(t, owner, "tagviewer", "viewer")
	e, v := clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, e, "tagger")
	namedLogin(t, v, "tagviewer")
	observed, err := s.ObservedFile(context.Background(), catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	tag := decodeResponse[TagDTO](t, e.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "Phase24 Café"}), 200))
	for _, label := range []string{" PHASE24 CAFE\u0301 ", "phase24 café"} {
		e.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: label}), 409).Body.Close()
	}
	sharp := decodeResponse[TagDTO](t, e.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "Straße"}), 200))
	e.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "STRASSE"}), 409).Body.Close()
	read := decodeResponse[TagDTO](t, v.call("GET", "/api/v1/tags/"+tag.ID, "", 200))
	if read.ID != tag.ID || read.Label != tag.Label {
		t.Fatal("collision changed identity", read)
	}
	input := TagSelectionCommand{PhotoIDs: []string{string(observed.PhotoID)}, TagIDs: []string{tag.ID, sharp.ID}, Limit: "100"}
	selection := decodeResponse[TagSelectionDTO](t, v.call("POST", "/api/v1/tags/selection", jsonCommand(t, input), 200))
	if len(selection.Photos) != 1 || len(selection.Tags) != 2 || selection.Tags[0].Assigned != "0" || len(selection.Conflicts) != 0 {
		t.Fatal("zero chosen membership", selection)
	}
	apply := TagMutationCommand{TagID: tag.ID, ExpectedTagRevision: tag.Revision, Action: "add", Photos: []TagPhotoCommand{{PhotoID: selection.Photos[0].PhotoID, ExpectedRevision: selection.Photos[0].Revision}}}
	m := decodeResponse[TagMutationDTO](t, e.call("POST", "/api/v1/tags/mutate", jsonCommand(t, apply), 200))
	if m.Completed != "1" || len(m.Outcomes) != 1 || m.Outcomes[0].Status != "applied" || m.HistoryID == "" {
		t.Fatal("mutation receipt", m)
	}
	ranked := decodeResponse[TagPage](t, v.call("GET", "/api/v1/tags?sort=count&limit=1", "", 200))
	if len(ranked.Tags) != 1 || ranked.Tags[0].ID != tag.ID || ranked.Tags[0].Assigned != "1" || ranked.NextCursor == "" {
		t.Fatal("photo count order", ranked)
	}
	v.call("GET", "/api/v1/tags?sort=unknown", "", 400).Body.Close()
	v.call("POST", "/api/v1/tags/mutate", jsonCommand(t, apply), 403).Body.Close()
	v.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "forbidden"}), 403).Body.Close()
	for _, action := range []string{"rename", "merge", "delete", "restore"} {
		v.call("POST", "/api/v1/tags/"+tag.ID+"/"+action, "{}", 403).Body.Close()
	}
	fresh := decodeResponse[TagSelectionDTO](t, v.call("GET", "/api/v1/library/photos/"+string(observed.PhotoID)+"/tags?limit=100", "", 200))
	if len(fresh.Tags) != 1 || fresh.Tags[0].TagID != tag.ID || fresh.Photos[0].Revision != m.Outcomes[0].Revision {
		t.Fatal("membership stale", fresh)
	}
	history := decodeResponse[TagHistoryPage](t, v.call("GET", "/api/v1/tags/"+tag.ID+"/history", "", 200))
	if len(history.History) != 2 || history.History[1].Actor != editor.ID {
		t.Fatal("revision/actor history", history)
	}
	rename := decodeResponse[TagMutationDTO](t, e.call("POST", "/api/v1/tags/"+tag.ID+"/rename", jsonCommand(t, TagRenameCommand{Label: "Renamed Café", ExpectedRevision: m.Tag.Revision}), 200))
	deleted := decodeResponse[TagMutationDTO](t, e.call("POST", "/api/v1/tags/"+tag.ID+"/delete", jsonCommand(t, TagRevisionCommand{ExpectedRevision: rename.Tag.Revision}), 200))
	read = decodeResponse[TagDTO](t, v.call("GET", "/api/v1/tags/"+tag.ID, "", 200))
	if !read.Deleted {
		t.Fatal("exact deleted read", read)
	}
	e.call("POST", "/api/v1/tags/"+tag.ID+"/restore", jsonCommand(t, TagRestoreCommand{HistoryID: deleted.HistoryID, ExpectedRevision: rename.Tag.Revision}), 409).Body.Close()
	restored := decodeResponse[TagMutationDTO](t, e.call("POST", "/api/v1/tags/"+tag.ID+"/restore", jsonCommand(t, TagRestoreCommand{HistoryID: deleted.HistoryID, ExpectedRevision: deleted.Tag.Revision}), 200))
	if restored.Tag.Deleted || restored.Tag.Assigned != "1" {
		t.Fatal(restored)
	}
	after, err := os.ReadFile(original)
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("catalog tags wrote source", err)
	}
	afterInfo, err := os.Stat(original)
	if err != nil || !afterInfo.ModTime().Equal(info.ModTime()) {
		t.Fatal("catalog tags changed source mtime", err)
	}
}

func TestTagAPIThousandChipsLegacyMetadataAndRequestBounds(t *testing.T) {
	_, s, c, _, _, file := productionMediaHost(t)
	c.client.Timeout = 30 * time.Second
	observed, err := s.ObservedFile(context.Background(), catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Photo(context.Background(), observed.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for i := range 1101 {
		labels = append(labels, fmt.Sprintf("chip-%04d", i))
	}
	edit := MetadataCommand{ExpectedRevision: strconv.FormatInt(p.Revision, 10), ExpectedPolicyRevision: strconv.FormatInt(info.Revision, 10), Tags: &labels}
	view := decodeResponse[MetadataResult](t, c.call("POST", "/api/v1/library/photos/"+string(p.ID)+"/metadata", jsonCommand(t, edit), 200))
	if len(view.Tags) != 1101 {
		t.Fatal("legacy metadata cap", len(view.Tags))
	}
	cursor := ""
	count := 0
	for {
		page := decodeResponse[TagSelectionDTO](t, c.call("GET", "/api/v1/library/photos/"+string(p.ID)+"/tags?limit=100&cursor="+cursor, "", 200))
		if len(page.Tags) > 100 {
			t.Fatal("unbounded chip page")
		}
		count += len(page.Tags)
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if count != 1101 {
		t.Fatal("chip pagination truncated", count)
	}
	selection := TagSelectionCommand{PhotoIDs: []string{string(p.ID)}, TagIDs: []string{}, Limit: "101"}
	c.call("POST", "/api/v1/tags/selection", jsonCommand(t, selection), 400).Body.Close()
	selection.Limit = "100"
	for range 101 {
		selection.TagIDs = append(selection.TagIDs, "1")
	}
	c.call("POST", "/api/v1/tags/selection", jsonCommand(t, selection), 400).Body.Close()
	body, _ := json.Marshal(TagMutationCommand{TagID: "1", ExpectedTagRevision: "1", Action: "add", Photos: []TagPhotoCommand{}})
	c.call("POST", "/api/v1/tags/mutate", string(body), 400).Body.Close()
}
