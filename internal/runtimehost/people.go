package runtimehost

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/scanning"
)

type PersonDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Count    int64  `json:"count"`
}
type FaceDTO struct {
	ID             string  `json:"id"`
	Representation string  `json:"representation"`
	FileID         string  `json:"fileId"`
	SourceRevision string  `json:"sourceRevision"`
	Person         string  `json:"person"`
	State          string  `json:"state"`
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	W              float64 `json:"w"`
	H              float64 `json:"h"`
	Basis          string  `json:"basis"`
	Provenance     string  `json:"provenance"`
	Revision       string  `json:"revision"`
}
type PeopleHistoryDTO struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Undone bool   `json:"undone"`
}
type PeopleDTO struct {
	People  []PersonDTO        `json:"people"`
	More    bool               `json:"more"`
	History []PeopleHistoryDTO `json:"history"`
}
type FacesDTO struct {
	Faces []FaceDTO `json:"faces"`
}
type PeopleCommand struct {
	Action           string   `json:"action"`
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	ExpectedRevision string   `json:"expectedRevision"`
	Target           string   `json:"target"`
	TargetRevision   string   `json:"targetRevision"`
	Faces            []string `json:"faces"`
}
type FaceCommand struct {
	Action           string   `json:"action"`
	ID               string   `json:"id"`
	FileID           string   `json:"fileId"`
	SourceRevision   string   `json:"sourceRevision"`
	ExpectedRevision string   `json:"expectedRevision"`
	Person           string   `json:"person"`
	State            string   `json:"state"`
	X                *float64 `json:"x"`
	Y                *float64 `json:"y"`
	W                *float64 `json:"w"`
	H                *float64 `json:"h"`
}
type FaceContextCommand struct {
	FileID         string `json:"fileId"`
	SourceRevision string `json:"sourceRevision"`
}
type FaceContextDTO struct {
	FileID         string `json:"fileId"`
	Representation string `json:"representation"`
	SourceRevision string `json:"sourceRevision"`
	Width          int64  `json:"width"`
	Height         int64  `json:"height"`
	Basis          string `json:"basis"`
	NeedsReview    bool   `json:"needsReview"`
	Offline        bool   `json:"offline"`
	Provenance     string `json:"provenance"`
}
type PeopleChangeDTO struct {
	HistoryID string `json:"historyId"`
}

func (l *listener) faceContext(ctx context.Context, in FaceContextCommand) (out FaceContextDTO, err error) {
	if l.host.scanner == nil {
		return out, fmt.Errorf("preview service unavailable")
	}
	id, err := catalog.ParseID(in.FileID)
	if err != nil {
		return out, fmt.Errorf("%w: invalid file", catalog.ErrInvariant)
	}
	file, err := l.host.store.ObservedFile(ctx, id)
	if err != nil {
		return out, err
	}
	if scanning.SourceRevision(file) != in.SourceRevision {
		return out, catalog.ErrConflict
	}
	preview, err := l.host.scanner.Preview(ctx, id, in.SourceRevision)
	if err != nil {
		return out, err
	}
	p, basis, err := geometry.PreviewBasis(preview.Provenance)
	if err != nil {
		return out, err
	}
	return FaceContextDTO{in.FileID, string(file.RepresentationID), in.SourceRevision, int64(p.Width), int64(p.Height), basis, basis != "upright_full", preview.Offline, preview.Provenance}, nil
}
func (l *listener) peopleRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/people/")
	if r.Method == "GET" && path == "list" {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			problem(w, 400, "Invalid people query")
			return
		}
		for key, values := range q {
			if (key != "after" && key != "q") || len(values) != 1 {
				problem(w, 400, "Invalid people query")
				return
			}
		}
		people, more, err := l.host.store.People(r.Context(), q.Get("after"), q.Get("q"))
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		history, err := l.host.store.PeopleHistory(r.Context())
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := PeopleDTO{People: []PersonDTO{}, More: more, History: []PeopleHistoryDTO{}}
		for _, p := range people {
			out.People = append(out.People, PersonDTO{p.ID, p.Name, strconv.FormatInt(p.Revision, 10), p.Count})
		}
		for _, h := range history {
			out.History = append(out.History, PeopleHistoryDTO{h.ID, h.Action, h.Undone})
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(path, "photos/") {
		id, err := catalog.ParseID(strings.TrimPrefix(path, "photos/"))
		if err != nil || r.URL.RawQuery != "" {
			problem(w, 400, "Invalid photo")
			return
		}
		id, err = l.host.store.ResolvePhotoID(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		faces, err := l.host.store.Faces(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := FacesDTO{Faces: []FaceDTO{}}
		for _, f := range faces {
			out.Faces = append(out.Faces, FaceDTO{f.ID, string(f.Representation), string(f.File), f.SourceRevision, f.Person, f.State, f.Region.X, f.Region.Y, f.Region.W, f.Region.H, f.Basis, f.Provenance, strconv.FormatInt(f.Revision, 10)})
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 404, "People route not found")
		return
	}
	if path == "context" {
		var in FaceContextCommand
		if !decode(w, r, &in) {
			return
		}
		out, err := l.faceContext(r.Context(), in)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	if path == "face" {
		var in FaceCommand
		if !decode(w, r, &in) {
			return
		}
		expected := int64(0)
		var err error
		if in.ID != "" {
			expected, err = jobRevision(in.ExpectedRevision)
			if err != nil {
				problem(w, 400, "Invalid face revision")
				return
			}
		}
		input := catalog.FaceInput{Face: catalog.Face{ID: in.ID, Person: in.Person, State: in.State}, Expected: expected}
		if in.Action == "state" {
			clock, err := l.host.store.CatalogRevision(r.Context())
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			context, err := l.faceContext(r.Context(), FaceContextCommand{in.FileID, in.SourceRevision})
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			if context.Offline {
				problem(w, 409, "Cannot confirm a face against an offline original")
				return
			}
			input.File, err = catalog.ParseID(context.FileID)
			if err != nil {
				problem(w, 400, "Invalid face source")
				return
			}
			input.SourceRevision = context.SourceRevision
			input.ExpectedClock = clock
		}
		if in.Action == "save" {
			if in.X == nil || in.Y == nil || in.W == nil || in.H == nil {
				problem(w, 400, "Complete normalized face coordinates required")
				return
			}
			input.Region = geometry.Rect{X: *in.X, Y: *in.Y, W: *in.W, H: *in.H}
			clock, err := l.host.store.CatalogRevision(r.Context())
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			context, err := l.faceContext(r.Context(), FaceContextCommand{in.FileID, in.SourceRevision})
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			if context.Offline {
				problem(w, 409, "Cannot confirm new geometry against an offline original")
				return
			}
			input.File, err = catalog.ParseID(context.FileID)
			if err != nil {
				problem(w, 400, "Invalid file")
				return
			}
			input.Representation, err = catalog.ParseID(context.Representation)
			if err != nil {
				problem(w, 400, "Invalid representation")
				return
			}
			input.SourceRevision = context.SourceRevision
			input.Basis = context.Basis
			input.Provenance = context.Provenance
			input.ExpectedClock = clock
		}
		history, err := l.host.store.SaveFace(r.Context(), input, in.Action)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, PeopleChangeDTO{history})
		return
	}
	if path == "edit" {
		var in PeopleCommand
		if !decode(w, r, &in) {
			return
		}
		if in.Action == "undo" {
			if err := l.host.store.UndoPeople(r.Context(), in.ID); err != nil {
				l.organizationProblem(w, err)
				return
			}
			l.host.Invalidate()
			reply(w, 200, PeopleChangeDTO{})
			return
		}
		expected := int64(0)
		var err error
		if in.Action != "create" {
			expected, err = jobRevision(in.ExpectedRevision)
			if err != nil {
				problem(w, 400, "Invalid person revision")
				return
			}
		}
		var history string
		if in.Action == "merge" || in.Action == "split" {
			target := int64(0)
			if in.Action == "merge" {
				target, err = jobRevision(in.TargetRevision)
				if err != nil {
					problem(w, 400, "Invalid target revision")
					return
				}
			}
			history, err = l.host.store.MergeSplitPeople(r.Context(), in.Action, in.ID, in.Target, in.Name, expected, target, in.Faces)
		} else {
			history, err = l.host.store.SavePerson(r.Context(), in.ID, in.Name, in.Action, expected)
		}
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, PeopleChangeDTO{history})
		return
	}
	problem(w, 404, "People route not found")
}
