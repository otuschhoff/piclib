package runtimehost

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

// PhotoDescriptionDTO returns the current description and its photo revision.
type PhotoDescriptionDTO struct {
	Source   string `json:"source"`
	HTML     string `json:"html"`
	Caption  string `json:"caption"`
	Revision string `json:"revision"`
}

// PhotoDescriptionEdit replaces the Markdown source at the expected revision.
type PhotoDescriptionEdit struct {
	Source           string `json:"source"`
	ExpectedRevision string `json:"expectedRevision"`
}

func photoDescriptionRoute(path string) bool {
	id, ok := strings.CutPrefix(path, "/api/v1/library/photos/")
	return ok && strings.HasSuffix(id, "/description") && strings.Count(id, "/") == 1
}

func (l *listener) photoDescriptionRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/")
	photo, err := catalog.ParseID(strings.TrimSuffix(path, "/description"))
	if err != nil || r.URL.RawQuery != "" {
		problem(w, 400, "Invalid photo description request")
		return
	}
	var result catalog.PhotoDescription
	if r.Method == http.MethodGet {
		result, err = store.PhotoDescription(r.Context(), photo)
	} else {
		// A missing or null source must not silently clear the description.
		var input struct {
			Source           *string `json:"source"`
			ExpectedRevision string  `json:"expectedRevision"`
		}
		if !decode(w, r, &input) {
			return
		}
		expected, parseErr := strconv.ParseInt(input.ExpectedRevision, 10, 64)
		if input.Source == nil || parseErr != nil || expected <= 0 {
			problem(w, 400, "A description source and valid photo revision are required")
			return
		}
		result, err = store.SetPhotoDescription(r.Context(), photo, expected, *input.Source)
	}
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	reply(w, 200, PhotoDescriptionDTO{
		Source:   result.Source,
		HTML:     result.HTML,
		Caption:  result.Caption,
		Revision: strconv.FormatInt(result.Revision, 10),
	})
}
