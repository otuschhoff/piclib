package runtimehost

import (
	"net/http"
	"github.com/otuschhoff/piclib/internal/catalog"
	"strconv"
	"strings"
)

type SmartRuleDTO struct {
	Search    string `json:"search"`
	Format    string `json:"format"`
	Year      string `json:"year"`
	MinRating *int64 `json:"minRating"`
}
type AlbumDTO struct {
	ID          string       `json:"id"`
	ParentID    string       `json:"parentId"`
	Kind        string       `json:"kind"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Rule        SmartRuleDTO `json:"rule"`
	Position    int64        `json:"position"`
	Revision    string       `json:"revision"`
}
type AlbumList struct {
	Albums []AlbumDTO `json:"albums"`
}
type AlbumCommand struct {
	ID               string       `json:"id"`
	ParentID         string       `json:"parentId"`
	Kind             string       `json:"kind"`
	Name             string       `json:"name"`
	Description      string       `json:"description"`
	Rule             SmartRuleDTO `json:"rule"`
	Position         int64        `json:"position"`
	ExpectedRevision string       `json:"expectedRevision"`
	Action           string       `json:"action"`
	Photos           []string     `json:"photos"`
}
type AlbumMembers struct {
	Photos []string `json:"photos"`
}

func albumDTO(a catalog.Album) AlbumDTO {
	parent := ""
	if a.Parent != nil {
		parent = string(*a.Parent)
	}
	rule := SmartRuleDTO{Search: a.Rule.Search, Format: a.Rule.Format, Year: a.Rule.Year}
	if a.Rule.MinRating != nil {
		v := int64(*a.Rule.MinRating)
		rule.MinRating = &v
	}
	return AlbumDTO{string(a.ID), parent, a.Kind, a.Name, a.Description, rule, int64(a.Position), strconv.FormatInt(a.Revision, 10)}
}
func (l *listener) albumsRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/albums")
	if r.Method == "GET" && r.URL.RawQuery == "" {
		if path == "" {
			albums, err := store.Albums(r.Context())
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			out := AlbumList{Albums: []AlbumDTO{}}
			for _, a := range albums {
				out.Albums = append(out.Albums, albumDTO(a))
			}
			reply(w, 200, out)
			return
		}
		if strings.HasPrefix(path, "/") && strings.HasSuffix(path, "/members") {
			id, err := catalog.ParseID(strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/members"))
			if err != nil {
				problem(w, 400, "Invalid album ID")
				return
			}
			photos, err := store.AlbumMembers(r.Context(), id)
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			out := AlbumMembers{Photos: []string{}}
			for _, id := range photos {
				out.Photos = append(out.Photos, string(id))
			}
			reply(w, 200, out)
			return
		}
	}
	if r.Method != "POST" || path != "" || r.URL.RawQuery != "" {
		problem(w, 404, "Album route not found")
		return
	}
	var input AlbumCommand
	if !decode(w, r, &input) {
		return
	}
	var id catalog.ID
	var err error
	expected := int64(0)
	if input.ID != "" {
		id, err = catalog.ParseID(input.ID)
		if err != nil {
			problem(w, 400, "Invalid album ID")
			return
		}
		expected, err = jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid album revision")
			return
		}
	}
	switch input.Action {
	case "save":
		if input.Position < 0 || input.Position > 1000000 {
			problem(w, 400, "Album position exceeds bounds")
			return
		}
		album := catalog.Album{ID: id, Kind: input.Kind, Name: input.Name, Description: input.Description, Position: int(input.Position), Rule: catalog.SmartRule{Search: input.Rule.Search, Format: input.Rule.Format, Year: input.Rule.Year}}
		if input.ParentID != "" {
			parent, err := catalog.ParseID(input.ParentID)
			if err != nil {
				problem(w, 400, "Invalid parent ID")
				return
			}
			album.Parent = &parent
		}
		if input.Rule.MinRating != nil {
			if *input.Rule.MinRating < 0 || *input.Rule.MinRating > 5 {
				problem(w, 400, "Rating must be 0-5")
				return
			}
			v := int(*input.Rule.MinRating)
			album.Rule.MinRating = &v
		}
		result, err := store.SaveAlbum(r.Context(), album, expected)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, albumDTO(result))
		return
	case "delete":
		err = store.DeleteAlbum(r.Context(), id, expected)
	case "add", "remove", "order":
		photos := []catalog.ID{}
		for _, v := range input.Photos {
			id, parseErr := catalog.ParseID(v)
			if parseErr != nil {
				problem(w, 400, "Invalid member ID")
				return
			}
			photos = append(photos, id)
		}
		err = store.EditAlbumMembers(r.Context(), id, expected, photos, input.Action)
	default:
		problem(w, 400, "Unknown album action")
		return
	}
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, OK{true})
}
