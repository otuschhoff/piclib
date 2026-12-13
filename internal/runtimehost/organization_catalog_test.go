package runtimehost

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"github.com/otuschhoff/piclib/internal/annotations"
	"github.com/otuschhoff/piclib/internal/catalog"
	"strconv"
	"strings"
	"testing"
)

func TestOrganizationErrorsKeepInternalFailuresDistinct(t *testing.T) {
	l := &listener{}
	for _, test := range []struct {
		err    error
		status int
	}{
		{catalog.ErrInvariant, 400},
		{annotations.ErrInvalidInput, 400},
		{catalog.ErrConflict, 409},
		{errors.New("private database failure"), 500},
	} {
		response := httptest.NewRecorder()
		l.organizationProblem(response, test.err)
		if response.Code != test.status {
			t.Fatalf("%v: HTTP %d instead of %d", test.err, response.Code, test.status)
		}
		if response.Code == 500 && strings.Contains(response.Body.String(), "private database") {
			t.Fatal("internal failure exposed to client")
		}
	}
}

func TestCommentsAlbumsVersionsAPIAndOriginalSafety(t *testing.T) {
	_, store, client, _, path, file := productionMediaHost(t)
	ctx := context.Background()
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	photo := string(observed.PhotoID)
	versions := decodeResponse[EditionList](t, client.call("GET", "/api/v1/editions/photos/"+photo, "", 200))
	if len(versions.Editions) != 1 || versions.Editions[0].FileID != file.ID {
		t.Fatalf("editions %+v", versions)
	}
	comments := decodeResponse[CommentList](t, client.call("GET", "/api/v1/annotations/photos/"+photo, "", 200))
	cmd := CommentCommand{PhotoID: photo, VersionID: versions.Editions[0].ID, Source: "**Expedition** ![tracker](https://example.test/secret.jpg)<script>bad()</script>", Format: "markdown", ExpectedRevision: comments.PhotoRevision, Action: "create"}
	saved := decodeResponse[CommentDTO](t, client.call("POST", "/api/v1/annotations/save", encoded(t, cmd), 200))
	if saved.VersionID != cmd.VersionID || !strings.Contains(saved.HTML, "<strong>Expedition</strong>") || strings.Contains(saved.HTML, "<img") || strings.Contains(saved.HTML, "<script") {
		t.Fatalf("unsafe/scope %+v", saved)
	}
	client.call("POST", "/api/v1/annotations/save", encoded(t, cmd), 409)
	browse := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse?q=Expedition", "", 200))
	if browse.Total != 1 {
		t.Fatal("comment FTS missing", browse)
	}
	cmd.ID = saved.ID
	cmd.ExpectedRevision = saved.Revision
	cmd.Action = "delete"
	deleted := decodeResponse[CommentDTO](t, client.call("POST", "/api/v1/annotations/save", encoded(t, cmd), 200))
	if !deleted.Deleted {
		t.Fatal("delete failed")
	}
	cmd.ExpectedRevision = deleted.Revision
	cmd.Action = "restore"
	client.call("POST", "/api/v1/annotations/save", encoded(t, cmd), 200)
	history := decodeResponse[CommentHistoryResult](t, client.call("GET", "/api/v1/annotations/history/"+saved.ID, "", 200))
	if len(history.History) != 3 {
		t.Fatal("history", history)
	}
	exported := client.call("GET", "/api/v1/annotations/photos/"+photo+"/export", "", 200)
	if !strings.Contains(exported.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal("export is not downloadable")
	}
	exported.Body.Close()
	album := decodeResponse[AlbumDTO](t, client.call("POST", "/api/v1/albums", encoded(t, AlbumCommand{Kind: "manual", Name: "Trip", Action: "save"}), 200))
	member := AlbumCommand{ID: album.ID, ExpectedRevision: album.Revision, Action: "add", Photos: []string{photo}}
	client.call("POST", "/api/v1/albums", encoded(t, member), 200)
	client.call("POST", "/api/v1/albums", encoded(t, member), 409)
	page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse?album="+album.ID+"&sort=album", "", 200))
	if page.Total != 1 {
		t.Fatal("album filter", page)
	}
	smart := decodeResponse[AlbumDTO](t, client.call("POST", "/api/v1/albums", encoded(t, AlbumCommand{Kind: "smart", Name: "Saved search", Rule: SmartRuleDTO{Search: "Expedition"}, Action: "save"}), 200))
	client.call("GET", "/api/v1/library/browse?album="+smart.ID+"&sort=album", "", 400)
	client.call("POST", "/api/v1/albums", encoded(t, AlbumCommand{Kind: "smart", Name: "Invalid filter", Rule: SmartRuleDTO{Format: "invalid"}, Action: "save"}), 400)
	other, err := store.CreatePhoto(ctx, "Other")
	if err != nil {
		t.Fatal(err)
	}
	edition, err := store.AddVersion(ctx, other.ID, other.Revision, 1, "New edition")
	if err != nil {
		t.Fatal(err)
	}
	group := GroupCommand{Photos: []string{photo, string(other.ID)}, Retained: photo, MetadataPhoto: photo, Preferred: string(edition.ID), Titles: []EditionTitle{}, Order: []string{}, Confirm: true}
	preview := decodeResponse[GroupPreviewDTO](t, client.call("POST", "/api/v1/editions/group/preview", encoded(t, group), 200))
	group.ExpectedCatalogRevision = preview.CatalogRevision
	result := decodeResponse[GroupResultDTO](t, client.call("POST", "/api/v1/editions/group/apply", encoded(t, group), 200))
	canonical := decodeResponse[PhotoSummary](t, client.call("GET", "/api/v1/library/photos/"+string(other.ID), "", 200))
	if canonical.ID != photo {
		t.Fatal("alias route failed", canonical)
	}
	scoped := decodeResponse[CommentList](t, client.call("GET", "/api/v1/annotations/photos/"+string(other.ID), "", 200))
	if len(scoped.Comments) != 1 {
		t.Fatal("alias comments failed")
	}
	client.call("POST", "/api/v1/editions/group/apply", encoded(t, group), 409)
	client.call("POST", "/api/v1/editions/group/undo", encoded(t, GroupUndoCommand{result.ID}), 200)
	// Transport blocks malformed and unknown fields before catalog mutations.
	client.call("POST", "/api/v1/annotations/save", `{"action":"create","unknown":true}`, 400)
	client.call("GET", "/api/v1/editions/photos/"+photo+"?unexpected=1", "", 400)
	client.call("POST", "/api/v1/albums", encoded(t, AlbumCommand{ID: album.ID, ExpectedRevision: strconv.Itoa(-1), Action: "delete"}), 400)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("catalog organization changed original bytes")
	}
}
