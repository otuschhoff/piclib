package runtimehost

import (
	"context"
	"io"
	"os"
	"testing"
)

func TestFaceStateAPIKeepsGeometryAndProvenance(t *testing.T) {
	h, _, client, _, _, file := productionMediaHost(t)
	h.scanner.RenderPreview = func(_ context.Context, f *os.File) ([]byte, string, error) {
		data, err := io.ReadAll(f)
		return data, `{"width":40,"height":30,"orientation":1,"orientationKnown":true,"cropMappingKnown":true}`, err
	}
	client.call("POST", "/api/v1/people/edit", encoded(t, PeopleCommand{Action: "create", Name: "Confirmed fixture"}), 200).Body.Close()
	person := decodeResponse[PeopleDTO](t, client.call("GET", "/api/v1/people/list", "", 200)).People[0]
	x, y, w, height := .1, .2, .3, .4
	command := FaceCommand{Action: "save", FileID: file.ID, SourceRevision: file.SourceRevision, State: "unknown", X: &x, Y: &y, W: &w, H: &height}
	client.call("POST", "/api/v1/people/face", encoded(t, command), 200).Body.Close()
	page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse", "", 200))
	path := "/api/v1/people/photos/" + page.Items[0].ID
	old := decodeResponse[FacesDTO](t, client.call("GET", path, "", 200)).Faces[0]
	state := FaceCommand{Action: "state", ID: old.ID, FileID: file.ID, SourceRevision: file.SourceRevision, ExpectedRevision: old.Revision, Person: person.ID, State: "confirmed"}
	client.call("POST", "/api/v1/people/face", encoded(t, state), 200).Body.Close()
	next := decodeResponse[FacesDTO](t, client.call("GET", path, "", 200)).Faces[0]
	if next.Person != person.ID || next.State != "confirmed" || next.X != old.X || next.Y != old.Y || next.W != old.W || next.H != old.H || next.Provenance != old.Provenance {
		t.Fatal("state confirmation mutated geometry/provenance", next)
	}
	client.call("POST", "/api/v1/people/face", encoded(t, state), 409).Body.Close()
	state.ExpectedRevision = next.Revision
	state.SourceRevision = "stale"
	client.call("POST", "/api/v1/people/face", encoded(t, state), 409).Body.Close()
}
