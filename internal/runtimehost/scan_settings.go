package runtimehost

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type ScanSettingsDTO struct {
	Workers        int    `json:"workers"`
	DefaultWorkers int    `json:"defaultWorkers"`
	MaxWorkers     int    `json:"maxWorkers"`
	Revision       string `json:"revision"`
}

type ScanSettingsCommand struct {
	Workers          int    `json:"workers"`
	ExpectedRevision string `json:"expectedRevision"`
}

func scanSettingsView(settings catalog.ScanSettings) ScanSettingsDTO {
	return ScanSettingsDTO{settings.Workers, catalog.DefaultScanWorkers, catalog.MaxScanWorkers, strconv.FormatInt(settings.Revision, 10)}
}

func (l *listener) scanSettingsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Scan settings require a durable catalog")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Scan settings queries are not supported")
		return
	}
	var settings catalog.ScanSettings
	var err error
	switch r.Method {
	case http.MethodGet:
		settings, err = l.host.store.ScanSettings(r.Context())
	case http.MethodPost:
		var input ScanSettingsCommand
		if !decode(w, r, &input) {
			return
		}
		var revision int64
		revision, err = jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid scan settings revision")
			return
		}
		settings, err = l.host.store.SetScanSettings(r.Context(), revision, input.Workers)
	default:
		problem(w, 405, "GET or POST required")
		return
	}
	if err != nil {
		if errors.Is(err, catalog.ErrInvariant) {
			problem(w, 400, "Choose 1 through "+strconv.Itoa(catalog.MaxScanWorkers)+" scan workers and a valid settings revision")
		} else {
			l.catalogProblem(w, err)
		}
		return
	}
	if r.Method == http.MethodPost {
		l.host.Invalidate()
	}
	reply(w, 200, scanSettingsView(settings))
}
