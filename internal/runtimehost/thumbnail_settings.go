package runtimehost

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type ThumbnailSettingsDTO struct {
	FetchWorkers           int    `json:"fetchWorkers"`
	GenerateWorkers        int    `json:"generateWorkers"`
	DefaultFetchWorkers    int    `json:"defaultFetchWorkers"`
	DefaultGenerateWorkers int    `json:"defaultGenerateWorkers"`
	MaxWorkers             int    `json:"maxWorkers"`
	Revision               string `json:"revision"`
}

type ThumbnailSettingsCommand struct {
	FetchWorkers     int    `json:"fetchWorkers"`
	GenerateWorkers  int    `json:"generateWorkers"`
	ExpectedRevision string `json:"expectedRevision"`
}

func (l *listener) thumbnailSettingsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Thumbnail settings require a durable catalog")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Thumbnail settings queries are not supported")
		return
	}
	var settings catalog.ThumbnailSettings
	var err error
	switch r.Method {
	case http.MethodGet:
		settings, err = l.host.store.ThumbnailSettings(r.Context())
	case http.MethodPost:
		var input ThumbnailSettingsCommand
		if !decode(w, r, &input) {
			return
		}
		revision, parseErr := jobRevision(input.ExpectedRevision)
		if parseErr != nil {
			problem(w, 400, "Invalid thumbnail settings revision")
			return
		}
		settings, err = l.host.store.SetThumbnailSettings(r.Context(), revision, input.FetchWorkers, input.GenerateWorkers)
	default:
		problem(w, 405, "GET or POST required")
		return
	}
	if err != nil {
		if errors.Is(err, catalog.ErrInvariant) {
			problem(w, 400, "Choose 1 through "+strconv.Itoa(catalog.MaxThumbnailWorkers)+" thumbnail workers and a valid settings revision")
		} else {
			l.catalogProblem(w, err)
		}
		return
	}
	if r.Method == http.MethodPost {
		if l.host.scanner != nil {
			if err := l.host.scanner.ConfigureThumbnails(settings); err != nil {
				l.catalogProblem(w, err)
				return
			}
		}
		l.host.Invalidate()
	}
	reply(w, 200, ThumbnailSettingsDTO{settings.FetchWorkers, settings.GenerateWorkers, catalog.DefaultThumbnailFetchWorkers, catalog.DefaultThumbnailGenerateWorkers, catalog.MaxThumbnailWorkers, strconv.FormatInt(settings.Revision, 10)})
}
