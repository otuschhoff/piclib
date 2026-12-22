package runtimehost

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

type BrowseVariant struct {
	Private        bool    `json:"private"`
	Managed        bool    `json:"managed"`
	ID             string  `json:"id"`
	Description    string  `json:"description"`
	Revision       string  `json:"revision"`
	FileID         string  `json:"fileId"`
	FileRevision   string  `json:"fileRevision"`
	RootID         string  `json:"rootId"`
	Path           string  `json:"path"`
	Status         string  `json:"status"`
	Format         string  `json:"format"`
	Width          int64   `json:"width"`
	Height         int64   `json:"height"`
	Date           string  `json:"date"`
	Camera         string  `json:"camera"`
	SourceRevision string  `json:"sourceRevision"`
	DateKey        string  `json:"dateKey"`
	Bucket         string  `json:"bucket"`
	Precision      string  `json:"precision"`
	DateState      string  `json:"dateState"`
	Latitude       float64 `json:"latitude"`
	Longitude      float64 `json:"longitude"`
	LocationState  string  `json:"locationState"`
	Place          string  `json:"place"`
}
type BrowseItem struct {
	BrowseVariant
	Coalesced bool            `json:"coalesced"`
	Variants  []BrowseVariant `json:"variants"`
}
type BrowseResult struct {
	Items    []BrowseItem `json:"items"`
	Total    int64        `json:"total"`
	Offset   int64        `json:"offset"`
	Revision string       `json:"revision"`
}
type ViewGroupDTO struct {
	Key       string  `json:"key"`
	Count     int64   `json:"count"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type ViewGroupsDTO struct {
	Groups   []ViewGroupDTO `json:"groups"`
	Revision string         `json:"revision"`
	More     bool           `json:"more"`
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
		case "q", "name", "dir", "dateFrom", "dateTo", "near", "albumAll", "albumAny", "personAll", "personAny", "sort", "direction", "format", "status", "storage", "root", "album", "at", "limit", "revision", "bucket", "bounds", "noLocation", "person", "faceState", "place", "country", "city", "placeName", "groups", "level", "after", "cell", "tagAny", "tagAll", "tagExclude", "coalesce":
		default:
			problem(w, 400, "Unsupported browse query")
			return
		}
		if len(values) != 1 {
			problem(w, 400, "Repeated browse parameter")
			return
		}
	}
	q := catalog.BrowseQuery{Search: query.Get("q"), Sort: query.Get("sort"), Direction: query.Get("direction"), Format: query.Get("format"), Status: query.Get("status"), Storage: query.Get("storage"), Limit: 200}
	q.Bucket = query.Get("bucket")
	q.Person = query.Get("person")
	q.FaceState = query.Get("faceState")
	q.Place = query.Get("place")
	q.Places = catalog.PlaceFilter{Country: query.Get("country"), City: query.Get("city"), Name: query.Get("placeName")}
	q.Cell = query.Get("cell")
	q.Name, q.Dir, q.DateFrom, q.DateTo = query.Get("name"), query.Get("dir"), query.Get("dateFrom"), query.Get("dateTo")
	for _, key := range []string{"name", "dir", "dateFrom", "dateTo"} {
		if query.Has(key) && query.Get(key) == "" {
			problem(w, 400, "Empty "+key+" filter")
			return
		}
	}
	for _, filter := range []struct {
		key string
		ids *[]string
	}{{"personAny", &q.PersonAny}, {"personAll", &q.PersonAll}} {
		if query.Has(filter.key) {
			if strings.Count(query.Get(filter.key), ",") >= 100 {
				problem(w, 400, "Filter requires at most 100 person UUIDs")
				return
			}
			*filter.ids = strings.Split(query.Get(filter.key), ",")
		}
	}
	if query.Has("coalesce") {
		if query.Get("coalesce") != "true" {
			problem(w, 400, "Invalid variant coalescing option")
			return
		}
		q.Coalesce = true
	}
	for _, filter := range []struct {
		key string
		ids *[]catalog.ID
	}{{"tagAny", &q.TagAny}, {"tagAll", &q.TagAll}, {"tagExclude", &q.TagExclude}, {"albumAny", &q.AlbumAny}, {"albumAll", &q.AlbumAll}} {
		if query.Has(filter.key) {
			if strings.Count(query.Get(filter.key), ",") >= 100 {
				problem(w, 400, "Filter requires at most 100 stable IDs")
				return
			}
			for _, value := range strings.Split(query.Get(filter.key), ",") {
				id, err := catalog.ParseID(value)
				if err != nil {
					problem(w, 400, "Invalid stable filter ID")
					return
				}
				*filter.ids = append(*filter.ids, id)
			}
		}
	}
	if query.Has("noLocation") {
		if query.Get("noLocation") != "true" {
			problem(w, 400, "Invalid no-location filter")
			return
		}
		q.NoLocation = true
	}
	if query.Has("bounds") {
		parts := strings.Split(query.Get("bounds"), ",")
		if len(parts) != 4 {
			problem(w, 400, "Bounds require south,west,north,east")
			return
		}
		var values [4]float64
		for i, part := range parts {
			values[i], err = strconv.ParseFloat(part, 64)
			if err != nil {
				problem(w, 400, "Invalid coordinate bounds")
				return
			}
		}
		q.Bounds = &catalog.Bounds{South: values[0], West: values[1], North: values[2], East: values[3]}
	}
	if query.Has("near") {
		parts := strings.Split(query.Get("near"), ",")
		if len(parts) != 3 {
			problem(w, 400, "Near requires latitude,longitude,radiusKm")
			return
		}
		var values [3]float64
		for i, part := range parts {
			values[i], err = strconv.ParseFloat(part, 64)
			if err != nil {
				problem(w, 400, "Invalid radius coordinates")
				return
			}
		}
		q.Near = &catalog.Near{Latitude: values[0], Longitude: values[1], RadiusKm: values[2]}
	}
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
	if query.Has("groups") {
		level := query.Get("level")
		if level == "" {
			level = "month"
		}
		result, err := l.host.store.ViewGroups(r.Context(), q, query.Get("groups"), level, query.Get("after"))
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := ViewGroupsDTO{Groups: []ViewGroupDTO{}, Revision: strconv.FormatInt(result.Revision, 10), More: result.More}
		for _, g := range result.Groups {
			out.Groups = append(out.Groups, ViewGroupDTO{g.Key, g.Count, g.Latitude, g.Longitude})
		}
		reply(w, 200, out)
		return
	}
	if query.Has("level") || query.Has("after") {
		problem(w, 400, "Grouping parameters require groups")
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
		primary, err := l.browseVariant(r.Context(), p, rootStates)
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		item := BrowseItem{BrowseVariant: primary, Coalesced: p.Coalesced, Variants: make([]BrowseVariant, 0, len(p.Variants))}
		for _, member := range p.Variants {
			variant, err := l.browseVariant(r.Context(), member, rootStates)
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			item.Variants = append(item.Variants, variant)
		}
		result.Items = append(result.Items, item)
	}
	reply(w, 200, result)
}

func (l *listener) browseVariant(ctx context.Context, p catalog.BrowseRecord, rootStates map[catalog.ID]string) (BrowseVariant, error) {
	item := BrowseVariant{Private: p.Private, Managed: p.Managed, ID: string(p.Photo), Description: p.Description, Revision: strconv.FormatInt(p.Revision, 10), Path: p.Path, Status: p.Status, Format: p.Format, Width: int64(p.Width), Height: int64(p.Height), Date: p.CaptureDate, Camera: p.Camera}
	item.DateKey, item.Bucket, item.Precision, item.DateState = p.View.DateKey, p.View.Bucket, p.View.Precision, p.View.DateState
	item.Latitude, item.Longitude, item.LocationState, item.Place = p.View.Latitude, p.View.Longitude, p.View.LocationState, p.View.Place
	if p.File != nil {
		file := p.Observed
		item.FileID, item.FileRevision, item.RootID = string(file.ID), strconv.FormatInt(file.Revision, 10), string(file.RootID)
		item.SourceRevision = scanning.SourceRevision(file)
		state, found := rootStates[file.RootID]
		if !found {
			root, err := l.host.store.AuthorizedRoot(ctx, file.RootID)
			if err != nil {
				return BrowseVariant{}, err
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
	return item, nil
}
