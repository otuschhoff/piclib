package runtimehost

import (
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"net/http"
	"strconv"
	"strings"
)

type EditionDTO struct {
	ID             string `json:"id"`
	PhotoID        string `json:"photoId"`
	Number         int64  `json:"number"`
	Title          string `json:"title"`
	Revision       string `json:"revision"`
	Position       int64  `json:"position"`
	FileID         string `json:"fileId"`
	SourceRevision string `json:"sourceRevision"`
}
type EditionList struct {
	Photo           PhotoSummary      `json:"photo"`
	Editions        []EditionDTO      `json:"editions"`
	CatalogRevision string            `json:"catalogRevision"`
	History         []GroupHistoryDTO `json:"history"`
}
type GroupHistoryDTO struct {
	ID            string `json:"id"`
	PhotoID       string `json:"photoId"`
	Kind          string `json:"kind"`
	CreatedAt     string `json:"createdAt"`
	AfterRevision string `json:"afterRevision"`
	Undone        bool   `json:"undone"`
}
type EditionTitle struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type EditionCommand struct {
	PhotoID          string   `json:"photoId"`
	VersionID        string   `json:"versionId"`
	ExpectedRevision string   `json:"expectedRevision"`
	Title            string   `json:"title"`
	Preferred        bool     `json:"preferred"`
	Order            []string `json:"order"`
}
type GroupCommand struct {
	Photos                  []string       `json:"photos"`
	Retained                string         `json:"retained"`
	Preferred               string         `json:"preferred"`
	MetadataPhoto           string         `json:"metadataPhoto"`
	Order                   []string       `json:"order"`
	Titles                  []EditionTitle `json:"titles"`
	ExpectedCatalogRevision string         `json:"expectedCatalogRevision"`
	Confirm                 bool           `json:"confirm"`
}
type GroupPreviewDTO struct {
	Photos          []PhotoSummary   `json:"photos"`
	Editions        []EditionDTO     `json:"editions"`
	Sources         []MetadataResult `json:"sources"`
	Comments        int64            `json:"comments"`
	Metadata        int64            `json:"metadata"`
	Memberships     int64            `json:"memberships"`
	CatalogRevision string           `json:"catalogRevision"`
}
type GroupResultDTO struct {
	ID              string `json:"id"`
	PhotoID         string `json:"photoId"`
	CatalogRevision string `json:"catalogRevision"`
}
type GroupUndoCommand struct {
	ID string `json:"id"`
}

func photoSummary(p catalog.Photo) PhotoSummary {
	var pref *string
	if p.PreferredVersion != nil {
		v := string(*p.PreferredVersion)
		pref = &v
	}
	return PhotoSummary{string(p.ID), p.Description, pref, strconv.FormatInt(p.Revision, 10), p.Private}
}
func editionDTO(v catalog.Edition) EditionDTO {
	file := ""
	if v.File != nil {
		file = string(*v.File)
	}
	return EditionDTO{string(v.ID), string(v.PhotoID), int64(v.Number), v.Title, strconv.FormatInt(v.Revision, 10), int64(v.Position), file, ""}
}
func (l *listener) editionsRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/editions/")
	if r.URL.RawQuery != "" {
		problem(w, 400, "Edition queries unsupported")
		return
	}
	if r.Method == "GET" && strings.HasPrefix(path, "photos/") {
		id, err := catalog.ParseID(strings.TrimPrefix(path, "photos/"))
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
		out := EditionList{Photo: photoSummary(view.Photo), Editions: []EditionDTO{}, CatalogRevision: strconv.FormatInt(view.CatalogRevision, 10), History: []GroupHistoryDTO{}}
		for _, h := range view.History {
			out.History = append(out.History, GroupHistoryDTO{string(h.ID), string(h.Photo), h.Kind, h.CreatedAt, strconv.FormatInt(h.AfterRevision, 10), h.Undone})
		}
		for _, v := range view.Editions {
			dto := editionDTO(v)
			if v.File != nil {
				file, err := store.ObservedFile(r.Context(), *v.File)
				if err != nil {
					l.organizationProblem(w, err)
					return
				}
				dto.SourceRevision = scanning.SourceRevision(file)
			}
			out.Editions = append(out.Editions, dto)
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" {
		problem(w, 404, "Edition route not found")
		return
	}
	if path == "edit" || path == "detach" {
		var input EditionCommand
		if !decode(w, r, &input) {
			return
		}
		photo, err := catalog.ParseID(input.PhotoID)
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		version, err := catalog.ParseID(input.VersionID)
		if err != nil {
			problem(w, 400, "Invalid version ID")
			return
		}
		expected, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid expected revision")
			return
		}
		if path == "detach" {
			result, err := store.DetachVersion(r.Context(), photo, version, expected)
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			l.host.Invalidate()
			reply(w, 200, GroupResultDTO{string(result.ID), string(result.Photo), strconv.FormatInt(result.CatalogRevision, 10)})
			return
		}
		order := []catalog.ID{}
		for _, v := range input.Order {
			id, err := catalog.ParseID(v)
			if err != nil {
				problem(w, 400, "Invalid edition order")
				return
			}
			order = append(order, id)
		}
		if err := store.EditVersion(r.Context(), photo, version, expected, input.Title, input.Preferred, order); err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, OK{true})
		return
	}
	if path == "group/undo" {
		var input GroupUndoCommand
		if !decode(w, r, &input) {
			return
		}
		id, err := catalog.ParseID(input.ID)
		if err != nil {
			problem(w, 400, "Invalid grouping ID")
			return
		}
		result, err := store.UndoGroup(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, GroupResultDTO{string(result.ID), string(result.Photo), strconv.FormatInt(result.CatalogRevision, 10)})
		return
	}
	if path != "group/preview" && path != "group/apply" {
		problem(w, 404, "Edition route not found")
		return
	}
	var input GroupCommand
	if !decode(w, r, &input) {
		return
	}
	value := catalog.GroupInput{Titles: map[catalog.ID]string{}, Confirm: input.Confirm}
	for _, v := range input.Photos {
		id, err := catalog.ParseID(v)
		if err != nil {
			problem(w, 400, "Invalid selected photo ID")
			return
		}
		value.Photos = append(value.Photos, id)
	}
	var err error
	value.Retained, err = catalog.ParseID(input.Retained)
	if err != nil {
		problem(w, 400, "Choose retained photo")
		return
	}
	value.Preferred, err = catalog.ParseID(input.Preferred)
	if err != nil {
		problem(w, 400, "Choose preferred edition")
		return
	}
	value.MetadataPhoto, err = catalog.ParseID(input.MetadataPhoto)
	if err != nil {
		problem(w, 400, "Choose photo-level metadata source")
		return
	}
	for _, v := range input.Order {
		id, err := catalog.ParseID(v)
		if err != nil {
			problem(w, 400, "Invalid order")
			return
		}
		value.Order = append(value.Order, id)
	}
	for _, v := range input.Titles {
		id, err := catalog.ParseID(v.ID)
		if err != nil {
			problem(w, 400, "Invalid title edition ID")
			return
		}
		if _, exists := value.Titles[id]; exists {
			problem(w, 400, "Duplicate title ID")
			return
		}
		value.Titles[id] = v.Title
	}
	if path == "group/apply" {
		value.ExpectedCatalogRevision, err = jobRevision(input.ExpectedCatalogRevision)
		if err != nil {
			problem(w, 400, "Invalid catalog revision")
			return
		}
		result, err := store.GroupPhotos(r.Context(), value)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, GroupResultDTO{string(result.ID), string(result.Photo), strconv.FormatInt(result.CatalogRevision, 10)})
		return
	}
	view, err := store.PreviewGroup(r.Context(), value)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	out := GroupPreviewDTO{Photos: []PhotoSummary{}, Editions: []EditionDTO{}, Sources: []MetadataResult{}, Comments: int64(view.Comments), Metadata: int64(view.Metadata), Memberships: int64(view.Memberships), CatalogRevision: strconv.FormatInt(view.CatalogRevision, 10)}
	for _, p := range view.Photos {
		out.Photos = append(out.Photos, photoSummary(p))
		meta, err := store.PhotoMetadata(r.Context(), p.ID)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out.Sources = append(out.Sources, metadataDTO(meta))
	}
	for _, v := range view.Editions {
		out.Editions = append(out.Editions, editionDTO(v))
	}
	latest, err := store.Versions(r.Context(), value.Retained)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	if latest.CatalogRevision != view.CatalogRevision {
		l.organizationProblem(w, catalog.ErrConflict)
		return
	}
	reply(w, 200, out)
}
