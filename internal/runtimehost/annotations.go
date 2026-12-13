package runtimehost

import (
	"errors"
	"log/slog"
	"net/http"
	"github.com/otuschhoff/piclib/internal/annotations"
	"github.com/otuschhoff/piclib/internal/catalog"
	"strconv"
	"strings"
)

type CommentDTO struct {
	ID            string `json:"id"`
	PhotoID       string `json:"photoId"`
	OriginPhotoID string `json:"originPhotoId"`
	VersionID     string `json:"versionId"`
	Source        string `json:"source"`
	HTML          string `json:"html"`
	Format        string `json:"format"`
	Author        string `json:"author"`
	Revision      string `json:"revision"`
	Deleted       bool   `json:"deleted"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}
type CommentList struct {
	Comments      []CommentDTO `json:"comments"`
	PhotoRevision string       `json:"photoRevision"`
}
type CommentCommand struct {
	ID               string `json:"id"`
	PhotoID          string `json:"photoId"`
	VersionID        string `json:"versionId"`
	Source           string `json:"source"`
	Format           string `json:"format"`
	ExpectedRevision string `json:"expectedRevision"`
	Action           string `json:"action"`
}
type CommentHistoryDTO struct {
	Revision  string `json:"revision"`
	PhotoID   string `json:"photoId"`
	VersionID string `json:"versionId"`
	Source    string `json:"source"`
	Format    string `json:"format"`
	Author    string `json:"author"`
	Deleted   bool   `json:"deleted"`
	UpdatedAt string `json:"updatedAt"`
}
type CommentHistoryResult struct {
	History []CommentHistoryDTO `json:"history"`
}
type MarkdownCommand struct {
	Source string `json:"source"`
	Format string `json:"format"`
}
type MarkdownResult struct {
	HTML string `json:"html"`
}

func commentDTO(c catalog.Comment) (CommentDTO, error) {
	html, _, err := annotations.Render(c.Source, c.Format)
	version := ""
	if c.Version != nil {
		version = string(*c.Version)
	}
	return CommentDTO{c.ID, string(c.Photo), string(c.Origin), version, c.Source, html, c.Format, c.Author, strconv.FormatInt(c.Revision, 10), c.Deleted, c.CreatedAt, c.UpdatedAt}, err
}
func (l *listener) organizationProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrUnmanaged) || errors.Is(err, catalog.ErrRootOverlap) || errors.Is(err, catalog.ErrArchiveStage) {
		l.jobProblem(w, err)
		return
	}
	if !errors.Is(err, catalog.ErrInvariant) && !errors.Is(err, catalog.ErrInvalidMetadata) && !errors.Is(err, annotations.ErrInvalidInput) {
		l.catalogProblem(w, err)
		return
	}
	slog.Warn("catalog organization edit rejected", "request_id", w.Header().Get("X-Piclib-Request-ID"), "error", err)
	problemCode(w, 400, "invalid_catalog_edit", err.Error())
}
func (l *listener) annotationsRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/annotations/")
	if r.Method == "GET" && strings.HasPrefix(path, "photos/") {
		parts := strings.Split(path, "/")
		if (len(parts) != 2 && len(parts) != 3) || (len(parts) == 3 && parts[2] != "export") || r.URL.RawQuery != "" {
			problem(w, 400, "Invalid comments request")
			return
		}
		id, err := catalog.ParseID(parts[1])
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		id, err = store.ResolvePhotoID(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		view, err := store.Versions(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		comments, err := store.Comments(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		if len(parts) == 3 {
			w.Header().Set("Content-Disposition", `attachment; filename="piclib-comments-`+string(id)+`.json"`)
			// Portable export contains literal source and stable scopes, not rendered HTML.
			reply(w, 200, struct {
				Schema   string            `json:"schema"`
				PhotoID  string            `json:"photoId"`
				Comments []catalog.Comment `json:"comments"`
			}{"piclib-comments-v1", string(id), comments})
			return
		}
		out := CommentList{Comments: []CommentDTO{}, PhotoRevision: strconv.FormatInt(view.Photo.Revision, 10)}
		for _, c := range comments {
			dto, err := commentDTO(c)
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			out.Comments = append(out.Comments, dto)
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(path, "history/") {
		id := strings.TrimPrefix(path, "history/")
		if _, err := store.Comment(r.Context(), id); err != nil {
			l.organizationProblem(w, err)
			return
		}
		q := r.URL.Query()
		if len(q) > 1 || len(q["before"]) > 1 || (len(q) == 1 && !q.Has("before")) {
			problem(w, 400, "Invalid history query")
			return
		}
		before := int64(0)
		var err error
		if q.Has("before") {
			before, err = jobRevision(q.Get("before"))
			if err != nil {
				problem(w, 400, "Invalid history revision")
				return
			}
		}
		history, err := store.CommentHistory(r.Context(), id, before)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := CommentHistoryResult{History: []CommentHistoryDTO{}}
		for _, h := range history {
			version := ""
			if h.Version != nil {
				version = string(*h.Version)
			}
			out.History = append(out.History, CommentHistoryDTO{strconv.FormatInt(h.Revision, 10), string(h.Photo), version, h.Source, h.Format, h.Author, h.Deleted, h.UpdatedAt})
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 404, "Comment route not found")
		return
	}
	if path == "preview" {
		var input MarkdownCommand
		if !decode(w, r, &input) {
			return
		}
		html, _, err := annotations.Render(input.Source, input.Format)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, MarkdownResult{html})
		return
	}
	if path != "save" {
		problem(w, 404, "Comment route not found")
		return
	}
	var input CommentCommand
	if !decode(w, r, &input) {
		return
	}
	expected, err := jobRevision(input.ExpectedRevision)
	if err != nil {
		problem(w, 400, "Invalid expected revision")
		return
	}
	value := catalog.CommentInput{Source: input.Source, Format: input.Format, Author: "Owner"}
	if input.VersionID != "" {
		id, err := catalog.ParseID(input.VersionID)
		if err != nil {
			problem(w, 400, "Invalid version ID")
			return
		}
		value.Version = &id
	}
	if input.Action == "create" || input.Action == "edit" {
		_, value.Readable, err = annotations.Render(input.Source, input.Format)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		if err := value.Validate(); err != nil {
			l.organizationProblem(w, err)
			return
		}
	}
	var result catalog.Comment
	if input.Action == "create" {
		id, err := catalog.ParseID(input.PhotoID)
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		result, err = store.CreateComment(r.Context(), id, expected, value)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
	} else {
		result, err = store.EditComment(r.Context(), input.ID, expected, value, input.Action)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
	}
	dto, err := commentDTO(result)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, dto)
}
