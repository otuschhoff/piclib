package runtimehost

import (
	"net/http"
	"net/url"
	"strconv"

	"piclib/internal/catalog"
	"piclib/internal/scanning"
	"piclib/internal/source"
)

type BrowseItem struct {
	ID             string `json:"id"`
	Description    string `json:"description"`
	Revision       string `json:"revision"`
	FileID         string `json:"fileId"`
	FileRevision   string `json:"fileRevision"`
	RootID         string `json:"rootId"`
	Path           string `json:"path"`
	Status         string `json:"status"`
	Format         string `json:"format"`
	Width          int64  `json:"width"`
	Height         int64  `json:"height"`
	Date           string `json:"date"`
	Camera         string `json:"camera"`
	SourceRevision string `json:"sourceRevision"`
}
type BrowseResult struct {
	Items    []BrowseItem `json:"items"`
	Total    int64        `json:"total"`
	Offset   int64        `json:"offset"`
	Revision string       `json:"revision"`
}

func (l *listener) browseRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.scanner == nil {
		problem(w, 503, "Production browsing unavailable")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "Malformed browse query")
		return
	}
	for key, values := range query {
		switch key {
		case "q", "sort", "direction", "format", "status", "root", "album", "at", "limit", "revision":
		default:
			problem(w, 400, "Unsupported browse query")
			return
		}
		if len(values) != 1 {
			problem(w, 400, "Repeated browse parameter")
			return
		}
	}
	q := catalog.BrowseQuery{Search: query.Get("q"), Sort: query.Get("sort"), Direction: query.Get("direction"), Format: query.Get("format"), Status: query.Get("status"), Limit: 200}
	if q.Sort == "" {
		q.Sort = "added"
	}
	if q.Direction == "" {
		q.Direction = "asc"
	}
	if query.Has("at") {
		q.Offset, err = strconv.Atoi(query.Get("at"))
		if err != nil || strconv.Itoa(q.Offset) != query.Get("at") {
			problem(w, 400, "Invalid window offset")
			return
		}
	}
	if query.Has("limit") {
		q.Limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil {
			problem(w, 400, "Invalid window size")
			return
		}
	}
	if query.Has("revision") {
		q.Revision, err = jobRevision(query.Get("revision"))
		if err != nil {
			problem(w, 400, "Invalid browse revision")
			return
		}
	}
	if query.Get("root") != "" {
		q.Root, err = catalog.ParseID(query.Get("root"))
		if err != nil {
			problem(w, 400, "Invalid root")
			return
		}
	}
	if query.Get("album") != "" {
		q.Album, err = catalog.ParseID(query.Get("album"))
		if err != nil {
			problem(w, 400, "Invalid album")
			return
		}
	}
	if err := q.Validate(); err != nil {
		problem(w, 400, err.Error())
		return
	}
	page, err := l.host.store.Browse(r.Context(), q)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	result := BrowseResult{Items: make([]BrowseItem, 0, len(page.Items)), Total: int64(page.Total), Offset: int64(page.Offset), Revision: strconv.FormatInt(page.Revision, 10)}
	rootStates := map[catalog.ID]string{}
	for _, p := range page.Items {
		item := BrowseItem{ID: string(p.Photo), Description: p.Description, Revision: strconv.FormatInt(p.Revision, 10), Path: p.Path, Status: p.Status, Format: p.Format, Width: int64(p.Width), Height: int64(p.Height), Date: p.CaptureDate, Camera: p.Camera}
		if p.File != nil {
			file := p.Observed
			item.FileID = string(file.ID)
			item.FileRevision = strconv.FormatInt(file.Revision, 10)
			item.RootID = string(file.RootID)
			item.SourceRevision = scanning.SourceRevision(file)
			state, found := rootStates[file.RootID]
			if !found {
				root, err := l.host.store.AuthorizedRoot(r.Context(), file.RootID)
				if err != nil {
					l.catalogProblem(w, err)
					return
				}
				if !root.Active {
					state = "revoked"
				} else if err := root.Source.Available(); err != nil {
					state = source.Classify(err).Code
				}
				rootStates[file.RootID] = state
			}
			if state != "" {
				item.Status = state
			}
		}
		result.Items = append(result.Items, item)
	}
	reply(w, 200, result)
}
