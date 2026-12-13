package runtimehost

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestPhotoPrivacyHTTPRolesDirectMediaAndCache(t *testing.T) {
	h, store, owner, _, _, file := productionMediaHost(t)
	setupOwner(t, owner)
	namedLogin(t, owner, "owner")
	createNamed(t, owner, "privacyeditor", "editor")
	createNamed(t, owner, "privacyviewer", "viewer")
	editor, viewer := clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, editor, "privacyeditor")
	namedLogin(t, viewer, "privacyviewer")
	page := decodeResponse[BrowseResult](t, owner.call("GET", "/api/v1/library/browse?sort=name&direction=asc&coalesce=true", "", 200))
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
	item := page.Items[0]
	before := decodeResponse[LibraryInfo](t, viewer.call("GET", "/api/v1/library", "", 200))
	command := map[string]any{"photos": []PhotoPrivacyRevisionDTO{{ID: item.ID, Revision: item.Revision}}, "private": true}
	for _, c := range []*testClient{editor, viewer} {
		c.call("POST", "/api/v1/library/photos/privacy", encoded(t, command), 403).Body.Close()
	}
	for _, suffix := range []string{"thumbnail", "preview", "original"} {
		viewer.call("GET", "/api/v1/media/files/"+file.ID+"/"+suffix+"?revision="+file.SourceRevision, "", 200).Body.Close()
	}
	owner.call("POST", "/api/v1/library/photos/privacy", `{"photos":[{"id":"`+item.ID+`","revision":"`+item.Revision+`"}]}`, 400).Body.Close()
	owner.call("POST", "/api/v1/library/photos/privacy", `{"photos":[{"id":"`+item.ID+`","revision":"`+item.Revision+`"}],"private":true,"unknown":1}`, 400).Body.Close()
	out := decodeResponse[PhotoPrivacyDTO](t, owner.call("POST", "/api/v1/library/photos/privacy", encoded(t, command), 200))
	if len(out.Photos) != 1 || !out.Photos[0].Private || out.Photos[0].Revision == item.Revision {
		t.Fatal("privacy response was not authoritative", out)
	}
	after := decodeResponse[LibraryInfo](t, viewer.call("GET", "/api/v1/library", "", 200))
	if after.PrivacyRevision == before.PrivacyRevision {
		t.Fatal("visibility invalidation missing", before, after)
	}
	for _, c := range []*testClient{editor, viewer} {
		for _, path := range []string{
			"library/photos/" + item.ID,
			"library/photos/" + item.ID + "/files",
			"library/photos/" + item.ID + "/metadata",
			"library/photos/" + item.ID + "/tags",
			"library/photos/" + item.ID + "/pairs",
			"annotations/photos/" + item.ID,
			"editions/photos/" + item.ID,
			"people/photos/" + item.ID,
			"library/files/" + file.ID + "/rotation",
		} {
			c.call("GET", "/api/v1/"+path, "", 404).Body.Close()
		}
		scoped := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?sort=name&direction=asc&coalesce=true", "", 200))
		if scoped.Total != 0 || len(scoped.Items) != 0 {
			t.Fatal("private browse leaked", scoped)
		}
		for _, suffix := range []string{"thumbnail", "preview", "original"} {
			url := c.base + "/api/v1/media/files/" + file.ID + "/" + suffix + "?revision=" + file.SourceRevision
			req, err := http.NewRequest("GET", url, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("If-None-Match", `"`+file.SourceRevision+`"`)
			response, err := c.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 404 {
				t.Fatalf("cached %s bypassed privacy: %d", suffix, response.StatusCode)
			}
		}
	}
	p, err := store.CreatePhoto(context.Background(), "unrelated public")
	if err != nil {
		t.Fatal(err)
	}
	editor.call("POST", "/api/v1/library/photos/"+string(p.ID)+"/metadata", encoded(t, MetadataCommand{ExpectedPolicyRevision: after.Revision, ExpectedRevision: strconv.FormatInt(p.Revision, 10), Description: ptrPrivacyString("public still editable")}), 200).Body.Close()
	restore := map[string]any{"photos": []PhotoPrivacyRevisionDTO{{ID: item.ID, Revision: out.Photos[0].Revision}}, "private": false}
	owner.call("POST", "/api/v1/library/photos/privacy", encoded(t, restore), 200).Body.Close()
	viewer.call("GET", "/api/v1/media/files/"+file.ID+"/thumbnail?revision="+file.SourceRevision, "", 200).Body.Close()
	photo, err := store.Photo(t.Context(), catalog.ID(item.ID))
	if err != nil || photo.Private {
		t.Fatal(photo, err)
	}
}

func ptrPrivacyString(s string) *string { return &s }
