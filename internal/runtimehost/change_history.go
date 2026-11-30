package runtimehost

import (
	"net/http"
	"strconv"

	"piclib/internal/catalog"
)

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
