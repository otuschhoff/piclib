package runtimehost

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type TagDTO struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Normalized string `json:"normalized"`
	Revision   string `json:"revision"`
	Assigned   string `json:"assigned"`
	Deleted    bool   `json:"deleted"`
	MergedInto string `json:"mergedInto"`
}
type TagPage struct {
	Tags       []TagDTO `json:"tags"`
	NextCursor string   `json:"nextCursor"`
	Revision   string   `json:"revision"`
}
type TagMembershipDTO struct {
	TagID    string `json:"tagId"`
	Label    string `json:"label"`
	Revision string `json:"revision"`
	Assigned string `json:"assigned"`
	Total    string `json:"total"`
}
type TagPhotoRevisionDTO struct {
	PhotoID  string `json:"photoId"`
	Revision string `json:"revision"`
}
type TagSelectionDTO struct {
	Tags       []TagMembershipDTO    `json:"tags"`
	Photos     []TagPhotoRevisionDTO `json:"photos"`
	NextCursor string                `json:"nextCursor"`
	Revision   string                `json:"revision"`
	Conflicts  []TagOutcomeDTO       `json:"conflicts"`
}
type TagSelectionCommand struct {
	PhotoIDs []string `json:"photoIds"`
	Cursor   string   `json:"cursor"`
	Limit    string   `json:"limit"`
	TagIDs   []string `json:"tagIds"`
}
type TagCreateCommand struct {
	Label string `json:"label"`
}
type TagPhotoCommand struct {
	PhotoID          string `json:"photoId"`
	ExpectedRevision string `json:"expectedRevision"`
}
type TagMutationCommand struct {
	TagID               string            `json:"tagId"`
	ExpectedTagRevision string            `json:"expectedTagRevision"`
	Action              string            `json:"action"`
	Photos              []TagPhotoCommand `json:"photos"`
}
type TagRenameCommand struct {
	Label            string `json:"label"`
	ExpectedRevision string `json:"expectedRevision"`
}
type TagRevisionCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
}
type TagMergeCommand struct {
	TargetID               string `json:"targetId"`
	ExpectedRevision       string `json:"expectedRevision"`
	ExpectedTargetRevision string `json:"expectedTargetRevision"`
}
type TagRestoreCommand struct {
	HistoryID        string `json:"historyId"`
	ExpectedRevision string `json:"expectedRevision"`
}
type TagOutcomeDTO struct {
	PhotoID  string `json:"photoId"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
	Message  string `json:"message"`
}
type TagMutationDTO struct {
	ID        string          `json:"id"`
	Tag       TagDTO          `json:"tag"`
	Outcomes  []TagOutcomeDTO `json:"outcomes"`
	Completed string          `json:"completed"`
	Total     string          `json:"total"`
	HistoryID string          `json:"historyId"`
}
type TagMergeDTO struct {
	Source   TagDTO `json:"source"`
	Target   TagDTO `json:"target"`
	Photos   string `json:"photos"`
	Shared   string `json:"shared"`
	Revision string `json:"revision"`
}
type TagHistoryDTO struct {
	ID        string          `json:"id"`
	TagID     string          `json:"tagId"`
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	CreatedAt string          `json:"createdAt"`
	Restored  bool            `json:"restored"`
	Outcomes  []TagOutcomeDTO `json:"outcomes"`
}
type TagHistoryPage struct {
	History    []TagHistoryDTO `json:"history"`
	NextCursor string          `json:"nextCursor"`
	Revision   string          `json:"revision"`
}

func tagDTO(t catalog.Tag) TagDTO {
	return TagDTO{string(t.ID), t.Label, t.Normalized, strconv.FormatInt(t.Revision, 10), strconv.FormatInt(t.Assigned, 10), t.Deleted, t.MergedInto}
}

func tagOutcomes(outcomes []catalog.TagOutcome) []TagOutcomeDTO {
	out := make([]TagOutcomeDTO, 0, len(outcomes))
	for _, o := range outcomes {
		revision := ""
		if o.Revision > 0 {
			revision = strconv.FormatInt(o.Revision, 10)
		}
		out = append(out, TagOutcomeDTO{string(o.Photo), o.Status, revision, o.Message})
	}
	return out
}

func tagMutationDTO(m catalog.TagMutation) TagMutationDTO {
	return TagMutationDTO{string(m.ID), tagDTO(m.Tag), tagOutcomes(m.Outcomes), strconv.FormatInt(m.Completed, 10), strconv.FormatInt(m.Total, 10), string(m.HistoryID)}
}

func tagPageLimit(value string) (int, error) {
	if value == "" {
		return 100, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != value {
		return 0, catalog.ErrInvariant
	}
	return limit, nil
}

func (l *listener) tagSelection(w http.ResponseWriter, r *http.Request, input TagSelectionCommand) {
	limit, err := tagPageLimit(input.Limit)
	if err != nil {
		problem(w, 400, "Tag page limit requires 1-100")
		return
	}
	ids := []catalog.ID{}
	for _, value := range input.PhotoIDs {
		id, err := catalog.ParseID(value)
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		ids = append(ids, id)
	}
	tagIDs := []catalog.ID{}
	for _, value := range input.TagIDs {
		id, err := catalog.ParseID(value)
		if err != nil {
			problem(w, 400, "Invalid tag ID")
			return
		}
		tagIDs = append(tagIDs, id)
	}
	page, err := l.host.store.TagSelection(r.Context(), ids, input.Cursor, limit, tagIDs)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	out := TagSelectionDTO{Tags: []TagMembershipDTO{}, Photos: []TagPhotoRevisionDTO{}, NextCursor: page.NextCursor, Revision: strconv.FormatInt(page.Revision, 10), Conflicts: tagOutcomes(page.Conflicts)}
	for _, t := range page.Tags {
		out.Tags = append(out.Tags, TagMembershipDTO{string(t.ID), t.Label, strconv.FormatInt(t.Revision, 10), strconv.FormatInt(t.Assigned, 10), strconv.FormatInt(t.Total, 10)})
	}
	for _, p := range page.Photos {
		out.Photos = append(out.Photos, TagPhotoRevisionDTO{string(p.Photo), strconv.FormatInt(p.Revision, 10)})
	}
	reply(w, 200, out)
}

func (l *listener) tagsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/"), "/")
		if len(parts) != 2 || parts[1] != "tags" || r.Method != "GET" {
			problem(w, 404, "Tag route not found")
			return
		}
		for key, values := range r.URL.Query() {
			if (key != "cursor" && key != "limit") || len(values) != 1 {
				problem(w, 400, "Unsupported tag query")
				return
			}
		}
		id, err := catalog.ParseID(parts[0])
		if err != nil {
			problem(w, 400, "Invalid photo ID")
			return
		}
		if _, err := l.host.store.Photo(r.Context(), id); err != nil {
			l.catalogProblem(w, err)
			return
		}
		l.tagSelection(w, r, TagSelectionCommand{PhotoIDs: []string{parts[0]}, Cursor: r.URL.Query().Get("cursor"), Limit: r.URL.Query().Get("limit")})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/tags")
	if r.Method == "GET" {
		query := r.URL.Query()
		for key, values := range query {
			if (key != "q" && key != "cursor" && key != "limit" && key != "includeDeleted" && !(key == "sort" && path == "")) || len(values) != 1 {
				problem(w, 400, "Unsupported tag query")
				return
			}
		}
		limit, err := tagPageLimit(query.Get("limit"))
		if err != nil {
			problem(w, 400, "Invalid tag page limit")
			return
		}
		if path == "" {
			if query.Has("includeDeleted") && query.Get("includeDeleted") != "true" && query.Get("includeDeleted") != "false" {
				problem(w, 400, "Invalid deleted tag choice")
				return
			}
			page, err := l.host.store.SortedTags(r.Context(), query.Get("q"), query.Get("cursor"), limit, query.Get("includeDeleted") == "true", query.Get("sort"))
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			out := TagPage{Tags: []TagDTO{}, NextCursor: page.NextCursor, Revision: strconv.FormatInt(page.Revision, 10)}
			for _, t := range page.Tags {
				out.Tags = append(out.Tags, tagDTO(t))
			}
			reply(w, 200, out)
			return
		}
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		if len(parts) == 1 && !query.Has("q") && !query.Has("includeDeleted") && !query.Has("cursor") && !query.Has("limit") {
			id, err := catalog.ParseID(parts[0])
			if err != nil {
				problem(w, 400, "Invalid tag ID")
				return
			}
			tag, err := l.host.store.Tag(r.Context(), id)
			if err != nil {
				l.organizationProblem(w, err)
				return
			}
			reply(w, 200, tagDTO(tag))
			return
		}
		if len(parts) != 2 || parts[1] != "history" || query.Has("q") || query.Has("includeDeleted") {
			problem(w, 404, "Tag history route not found")
			return
		}
		id, err := catalog.ParseID(parts[0])
		if err != nil {
			problem(w, 400, "Invalid tag ID")
			return
		}
		page, err := l.host.store.TagHistory(r.Context(), id, query.Get("cursor"), limit)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := TagHistoryPage{History: []TagHistoryDTO{}, NextCursor: page.NextCursor, Revision: strconv.FormatInt(page.Revision, 10)}
		for _, h := range page.History {
			out.History = append(out.History, TagHistoryDTO{string(h.ID), string(h.TagID), h.Action, h.Actor, h.CreatedAt, h.Restored, tagOutcomes(h.Outcomes)})
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 400, "Tag actions require POST without query")
		return
	}
	switch path {
	case "":
		var input TagCreateCommand
		if !decode(w, r, &input) {
			return
		}
		tag, err := l.host.store.CreateTag(r.Context(), input.Label)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, tagDTO(tag))
		return
	case "/selection":
		var input TagSelectionCommand
		if !decode(w, r, &input) {
			return
		}
		l.tagSelection(w, r, input)
		return
	case "/mutate":
		var input TagMutationCommand
		if !decode(w, r, &input) {
			return
		}
		id, err := catalog.ParseID(input.TagID)
		if err != nil {
			problem(w, 400, "Invalid tag ID")
			return
		}
		expected, err := jobRevision(input.ExpectedTagRevision)
		if err != nil {
			problem(w, 400, "Expected tag revision required")
			return
		}
		photos := []catalog.TagPhotoInput{}
		for _, p := range input.Photos {
			photo, err := catalog.ParseID(p.PhotoID)
			if err != nil {
				problem(w, 400, "Invalid photo ID")
				return
			}
			revision, err := jobRevision(p.ExpectedRevision)
			if err != nil {
				problem(w, 400, "Expected photo revision required")
				return
			}
			photos = append(photos, catalog.TagPhotoInput{Photo: photo, ExpectedRevision: revision})
		}
		ctx := r.Context()
		if group := r.Header.Get("X-Piclib-Change-Group"); group != "" {
			if len(group) > 64 || strings.IndexFunc(group, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-')
			}) >= 0 {
				problem(w, 400, "Invalid edit group")
				return
			}
			ctx = catalog.WithChangeGroup(ctx, group)
		}
		result, err := l.host.store.MutateTags(ctx, id, expected, input.Action, photos)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, tagMutationDTO(result))
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 2 {
		problem(w, 404, "Tag action not found")
		return
	}
	id, err := catalog.ParseID(parts[0])
	if err != nil {
		problem(w, 400, "Invalid tag ID")
		return
	}
	var expected, targetExpected int64
	var label string
	var target catalog.ID
	switch parts[1] {
	case "rename":
		var input TagRenameCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err = jobRevision(input.ExpectedRevision)
		label = input.Label
	case "delete":
		var input TagRevisionCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err = jobRevision(input.ExpectedRevision)
	case "merge-preview", "merge":
		var input TagMergeCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err = jobRevision(input.ExpectedRevision)
		if err == nil {
			targetExpected, err = jobRevision(input.ExpectedTargetRevision)
		}
		if err == nil {
			target, err = catalog.ParseID(input.TargetID)
		}
	case "restore":
		var input TagRestoreCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err = jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Expected tag revision required")
			return
		}
		history, err := catalog.ParseID(input.HistoryID)
		if err != nil {
			problem(w, 400, "Invalid tag history ID")
			return
		}
		result, err := l.host.store.RestoreTagHistory(r.Context(), id, history, expected)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, tagMutationDTO(result))
		return
	default:
		problem(w, 404, "Tag action not found")
		return
	}
	if err != nil {
		problem(w, 400, "Invalid tag revision/target")
		return
	}
	if parts[1] == "merge-preview" {
		result, err := l.host.store.PreviewTagMerge(r.Context(), id, target, expected, targetExpected)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, TagMergeDTO{tagDTO(result.Source), tagDTO(result.Target), strconv.FormatInt(result.Photos, 10), strconv.FormatInt(result.Shared, 10), strconv.FormatInt(result.Revision, 10)})
		return
	}
	result, err := l.host.store.ManageTag(r.Context(), id, expected, parts[1], label, target, targetExpected)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	reply(w, 200, tagMutationDTO(result))
}
