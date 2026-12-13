package runtimehost

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func (l *listener) changeStackRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Invalid undo stack request")
		return
	}
	if r.Method == http.MethodGet {
		out, err := store.ChangeStack(r.Context())
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	var input struct {
		Version   string `json:"version"`
		Direction string `json:"direction"`
	}
	if !decode(w, r, &input) {
		return
	}
	out, err := store.StepChangeStack(r.Context(), input.Version, input.Direction)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	reply(w, 200, out)
}

func photoHistoryRoute(path string) bool {
	id, ok := strings.CutPrefix(path, "/api/v1/library/photos/")
	return ok && strings.HasSuffix(id, "/history") && strings.Count(id, "/") == 1
}

func (l *listener) photoHistoryRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	photo, err := catalog.ParseID(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/"), "/history"))
	if err != nil {
		problem(w, 400, "Invalid photo ID")
		return
	}
	if r.Method == http.MethodGet {
		var before int64
		if value := r.URL.Query().Get("before"); value != "" {
			before, err = strconv.ParseInt(value, 10, 64)
		}
		if err != nil {
			problem(w, 400, "Invalid photo history cursor")
			return
		}
		out, err := store.PhotoChangeHistory(r.Context(), photo, before)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Invalid photo history restore request")
		return
	}
	var input struct {
		ID               string `json:"id"`
		Side             string `json:"side"`
		ExpectedRevision string `json:"expectedRevision"`
	}
	if !decode(w, r, &input) {
		return
	}
	event, e1 := strconv.ParseInt(input.ID, 10, 64)
	expected, e2 := strconv.ParseInt(input.ExpectedRevision, 10, 64)
	if e1 != nil || e2 != nil {
		problem(w, 400, "Invalid history event or photo revision")
		return
	}
	out, err := store.RestorePhotoHistoryText(r.Context(), photo, event, expected, input.Side)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	reply(w, 200, out)
}
func (l *listener) changeHistoryRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		var before int64
		var photo, target catalog.ID
		var err error
		if q.Get("before") != "" {
			before, err = strconv.ParseInt(q.Get("before"), 10, 64)
		}
		if err == nil && q.Get("photo") != "" {
			photo, err = catalog.ParseID(q.Get("photo"))
		}
		if err == nil && q.Get("target") != "" {
			target, err = catalog.ParseID(q.Get("target"))
		}
		if err != nil {
			problem(w, 400, "Invalid change history filter")
			return
		}
		out, err := store.ListCatalogChanges(r.Context(), before, q.Get("kind"), photo, target)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		problem(w, 400, "Invalid change replay request")
		return
	}
	var input struct {
		ID        string `json:"id"`
		Version   string `json:"version"`
		Direction string `json:"direction"`
	}
	if !decode(w, r, &input) {
		return
	}
	id, e1 := strconv.ParseInt(input.ID, 10, 64)
	version, e2 := strconv.ParseInt(input.Version, 10, 64)
	if e1 != nil || e2 != nil {
		problem(w, 400, "Invalid change or replay version")
		return
	}
	out, err := store.ReplayCatalogChange(r.Context(), id, version, input.Direction)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	reply(w, 200, out)
}
