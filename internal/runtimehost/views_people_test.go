package runtimehost

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
)

func TestPhase14RealCatalogViewsAndManualPeopleAPI(t *testing.T) {
	h, s, c, _, path, file := productionMediaHost(t)
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	h.scanner.RenderPreview = func(ctx context.Context, fd *os.File) ([]byte, string, error) {
		p, err := tools.RenderFile(ctx, fd, 1280, false)
		if err != nil {
			return nil, "", err
		}
		data, err := json.Marshal(p.Provenance)
		return p.JPEG, string(data), err
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.ObservedFile(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	metadataURL := "/api/v1/library/photos/" + string(f.PhotoID) + "/metadata"
	initial := decodeResponse[MetadataResult](t, c.call("GET", metadataURL, "", 200))
	zero := 0.0
	offset := int64(120)
	edit := MetadataCommand{ExpectedRevision: initial.Revision, ExpectedPolicyRevision: initial.PolicyRevision, Date: &MetadataDate{Original: "camera", Local: "2024-01-01T00:15", Precision: "minute", OffsetMinutes: &offset}, Location: &MetadataLocation{Latitude: &zero, Longitude: &zero, Place: "Gulf of Guinea"}}
	c.call("POST", metadataURL, encoded(t, edit), 200).Body.Close()
	groups := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?groups=timeline&level=day", "", 200))
	if len(groups.Groups) != 1 || groups.Groups[0].Key != "2023-12-31" {
		t.Fatal("UTC API groups", groups)
	}
	page := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?bucket=2023-12-31&bounds=-1,-1,1,1&place=Guinea", "", 200))
	if page.Total != 1 || page.Items[0].DateState != "utc" || page.Items[0].LocationState != "located" {
		t.Fatal("linked view filters", page)
	}
	context := decodeResponse[FaceContextDTO](t, c.call("POST", "/api/v1/people/context", encoded(t, FaceContextCommand{file.ID, file.SourceRevision}), 200))
	if context.Width != 40 || context.Height != 30 || context.Basis != "representation_preview" || !context.NeedsReview {
		t.Fatal("actual render geometry", context)
	}
	created := decodeResponse[PeopleChangeDTO](t, c.call("POST", "/api/v1/people/edit", encoded(t, PeopleCommand{Action: "create", Name: "Manual fixture"}), 200))
	if created.HistoryID == "" {
		t.Fatal("missing durable undo")
	}
	people := decodeResponse[PeopleDTO](t, c.call("GET", "/api/v1/people/list", "", 200))
	if len(people.People) != 1 {
		t.Fatal(people)
	}
	person := people.People[0]
	x, y, width, height := .1, .2, .2, .3
	in := FaceCommand{Action: "save", FileID: file.ID, SourceRevision: file.SourceRevision, State: "confirmed", Person: person.ID, X: &x, Y: &y, W: &width, H: &height}
	omitted := in
	omitted.X = nil
	c.call("POST", "/api/v1/people/face", encoded(t, omitted), 400).Body.Close()
	c.call("POST", "/api/v1/people/face", `{"action":"save","state":"unknown","fileId":"`+file.ID+`","sourceRevision":"`+file.SourceRevision+`"}`, 400).Body.Close()
	c.call("POST", "/api/v1/people/face", encoded(t, in), 200).Body.Close()
	regions := decodeResponse[FacesDTO](t, c.call("GET", "/api/v1/people/photos/"+string(f.PhotoID), "", 200))
	if len(regions.Faces) != 1 || regions.Faces[0].Person != person.ID || !strings.Contains(regions.Faces[0].Provenance, "orientation") {
		t.Fatal(regions)
	}
	page = decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?person="+person.ID, "", 200))
	if page.Total != 1 {
		t.Fatal(page)
	}
	in.ID = regions.Faces[0].ID
	in.ExpectedRevision = "999"
	c.call("POST", "/api/v1/people/face", encoded(t, in), 409).Body.Close()
	in.ExpectedRevision = regions.Faces[0].Revision
	width = 2
	c.call("POST", "/api/v1/people/face", encoded(t, in), 400).Body.Close()
	width = .2
	in.SourceRevision = strings.Repeat("b", 64)
	c.call("POST", "/api/v1/people/face", encoded(t, in), 409).Body.Close()
	csrf := c.session.CSRF
	c.session.CSRF = ""
	c.call("POST", "/api/v1/people/edit", encoded(t, PeopleCommand{Action: "create", Name: "No CSRF"}), 403).Body.Close()
	c.session.CSRF = csrf
	anonymous := clientFor(t, c.base)
	anonymous.call("GET", "/api/v1/people/list", "", 401).Body.Close()
	for _, query := range []string{"?bounds=NaN,0,1,2", "?bounds=-91,0,1,2", "?bounds=0,0,1", "?bucket=2024-02-31", "?bucket=partial:2024-02-01", "?bucket=partial:unknown", "?faceState=guessed", "?person=not-an-id", "?noLocation=true&bounds=0,0,1,1", "?groups=bogus"} {
		c.call("GET", "/api/v1/library/browse"+query, "", 400).Body.Close()
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("view/people operations modified original", err)
	}
}
