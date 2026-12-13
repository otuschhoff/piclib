package runtimehost

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type PairMemberDTO struct {
	FileID       string `json:"fileId"`
	PhotoID      string `json:"photoId"`
	Path         string `json:"path"`
	FileRevision string `json:"fileRevision"`
}
type PairDTO struct {
	ID       string        `json:"id"`
	Revision string        `json:"revision"`
	Raw      PairMemberDTO `json:"raw"`
	JPEG     PairMemberDTO `json:"jpeg"`
	Source   string        `json:"source"`
}
type PairList struct {
	Pairs []PairDTO `json:"pairs"`
}
type PairCommand struct {
	RawFileID            string `json:"rawFileId"`
	JPEGFileID           string `json:"jpegFileId"`
	ExpectedRawRevision  string `json:"expectedRawRevision"`
	ExpectedJPEGRevision string `json:"expectedJpegRevision"`
}

func pairDTO(pair catalog.RawJPEGPair) PairDTO {
	member := func(m catalog.PairMember) PairMemberDTO {
		return PairMemberDTO{string(m.FileID), string(m.PhotoID), m.RelativePath, strconv.FormatInt(m.FileRevision, 10)}
	}
	return PairDTO{string(pair.ID), strconv.FormatInt(pair.Revision, 10), member(pair.Raw), member(pair.JPEG), pair.Source}
}
func (l *listener) pairingRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.scanner == nil {
		problem(w, 503, "Production pairing unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Pair queries unsupported")
		return
	}
	store := l.host.store
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/library/"), "/")
	if r.Method == "GET" && len(parts) == 3 && parts[0] == "photos" && parts[2] == "pairs" {
		id, err := catalog.ParseID(parts[1])
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		photo, err := store.Photo(r.Context(), id)
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		if photo.Deleted {
			l.catalogProblem(w, catalog.ErrNotFound)
			return
		}
		pairs, err := store.PairsByPhoto(r.Context(), id)
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		result := PairList{Pairs: make([]PairDTO, 0, len(pairs))}
		for _, pair := range pairs {
			result.Pairs = append(result.Pairs, pairDTO(pair))
		}
		reply(w, 200, result)
		return
	}
	if r.Method == "POST" && len(parts) == 1 && parts[0] == "pairs" {
		var input PairCommand
		if !decode(w, r, &input) {
			return
		}
		raw, err := catalog.ParseID(input.RawFileID)
		if err != nil {
			problem(w, 400, "Invalid RAW file ID")
			return
		}
		jpeg, err := catalog.ParseID(input.JPEGFileID)
		if err != nil {
			problem(w, 400, "Invalid JPEG file ID")
			return
		}
		rawRevision, err := jobRevision(input.ExpectedRawRevision)
		if err != nil {
			problem(w, 400, "Invalid RAW revision")
			return
		}
		jpegRevision, err := jobRevision(input.ExpectedJPEGRevision)
		if err != nil {
			problem(w, 400, "Invalid JPEG revision")
			return
		}
		pair, err := store.Pair(r.Context(), raw, jpeg, rawRevision, jpegRevision)
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, pairDTO(pair))
		return
	}
	if r.Method == "POST" && len(parts) == 3 && parts[0] == "pairs" && parts[2] == "remove" {
		id, err := catalog.ParseID(parts[1])
		if err != nil {
			problem(w, 400, "Invalid pair ID")
			return
		}
		var input RevisionCommand
		if !decode(w, r, &input) {
			return
		}
		revision, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid pair revision")
			return
		}
		if err := store.Unpair(r.Context(), id, revision); err != nil {
			l.catalogProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, OK{true})
		return
	}
	problem(w, 404, "Pair route not found")
}
