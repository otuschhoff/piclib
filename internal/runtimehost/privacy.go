package runtimehost

import (
	"net/http"
	"strconv"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type PhotoPrivacyRevisionDTO struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}
type PhotoPrivacyCommand struct {
	Photos  []PhotoPrivacyRevisionDTO `json:"photos"`
	Private *bool                     `json:"private"`
}
type PhotoPrivacyDTO struct {
	Revision string         `json:"revision"`
	Photos   []PhotoSummary `json:"photos"`
}

func (l *listener) photoPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	var input PhotoPrivacyCommand
	if !decode(w, r, &input) {
		return
	}
	if input.Private == nil || len(input.Photos) == 0 || len(input.Photos) > 200 || r.URL.RawQuery != "" {
		problem(w, 400, "Provide private and 1-200 photo revisions")
		return
	}
	photos := make([]catalog.PhotoPrivacyRevision, 0, len(input.Photos))
	for _, p := range input.Photos {
		id, err := catalog.ParseID(p.ID)
		revision, revisionErr := jobRevision(p.Revision)
		if err != nil || revisionErr != nil {
			problem(w, 400, "Invalid photo ID or revision")
			return
		}
		photos = append(photos, catalog.PhotoPrivacyRevision{ID: id, Revision: revision})
	}
	revision, updated, err := l.host.store.SetPhotoPrivacy(r.Context(), photos, *input.Private)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	out := PhotoPrivacyDTO{Revision: strconv.FormatInt(revision, 10), Photos: []PhotoSummary{}}
	for _, p := range updated {
		out.Photos = append(out.Photos, summary(p))
	}
	l.host.mu.Lock()
	l.host.catalogChangedLocked()
	l.host.mu.Unlock()
	reply(w, 200, out)
}
