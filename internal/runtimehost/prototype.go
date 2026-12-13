package runtimehost

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/prototype"
)

type GridReport struct {
	Count           int     `json:"count"`
	Engine          string  `json:"engine"`
	WarmP95         float64 `json:"warmP95"`
	FrameP95        float64 `json:"frameP95"`
	WarmSamples     int     `json:"warmSamples"`
	Frames          int     `json:"frames"`
	MaxCells        int     `json:"maxCells"`
	CellLimit       int     `json:"cellLimit"`
	MaxImages       int     `json:"maxImages"`
	MaxPages        int     `json:"maxPages"`
	MaxCachedImages int     `json:"maxCachedImages"`
	MaxCachedPages  int     `json:"maxCachedPages"`
	Cancelled       int     `json:"cancelled"`
	Interactions    bool    `json:"interactions"`
	Error           string  `json:"error"`
	Updates         int     `json:"updates"`
	Invalidations   int     `json:"invalidations"`
	WarmVisible     int     `json:"warmVisible"`
}

func (r GridReport) Validate(count int) error {
	if r.Count != count || r.Engine == "" || len(r.Engine) > 512 || r.Error != "" || !r.Interactions ||
		r.WarmSamples < 5 || r.Frames < 180 || math.IsNaN(r.WarmP95) || math.IsNaN(r.FrameP95) ||
		r.WarmP95 <= 0 || r.WarmP95 > 1000 || r.FrameP95 <= 0 || r.FrameP95 > 33 ||
		r.MaxCells < 1 || r.CellLimit < 1 || r.MaxCells > r.CellLimit || r.MaxImages < 1 || r.MaxImages > 6 ||
		r.MaxPages < 1 || r.MaxPages > 2 || r.MaxCachedImages < 100 || r.MaxCachedImages > 240 || r.MaxCachedPages < 1 || r.MaxCachedPages > 6 || r.Cancelled < 1 ||
		r.Updates < 10 || r.Invalidations < 10 || r.WarmVisible != 100 {
		return fmt.Errorf("grid decision gate failed: %+v", r)
	}
	return nil
}

func (h *Host) SetPrototype(library *prototype.Library) { h.prototype = library }
func (h *Host) PrototypeFiles(names []string, source string) error {
	if h.prototype == nil {
		return fmt.Errorf("photo-grid prototype is not enabled")
	}
	if err := h.prototype.Files(names, source); err != nil {
		return err
	}
	h.mu.Lock()
	h.changedLocked()
	h.mu.Unlock()
	return nil
}

func (l *listener) prototypeRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	h := l.host
	p := h.prototype
	if p == nil {
		if r.URL.Path == "/api/v1/prototype" {
			reply(w, 200, prototype.Info{})
			return
		}
		http.NotFound(w, r)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/prototype")
	if r.Method == http.MethodGet {
		switch {
		case path == "":
			info := p.Info()
			info.Smoke = l.desktop && info.Smoke
			reply(w, 200, info)
		case path == "/photos":
			at := 0
			var err error
			if raw := r.URL.Query().Get("at"); raw != "" {
				at, err = strconv.Atoi(raw)
			}
			if err != nil || (r.URL.Query().Get("cursor") != "" && r.URL.Query().Get("at") != "") {
				problem(w, 400, "invalid window seek")
				return
			}
			page, err := p.Page(r.URL.Query().Get("q"), r.URL.Query().Get("scope"), r.URL.Query().Get("cursor"), at)
			if err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, prototype.ErrStaleCursor) {
					status = http.StatusConflict
				}
				problem(w, status, err.Error())
				return
			}
			reply(w, 200, page)
		case strings.HasPrefix(path, "/thumb/"):
			size, err := strconv.Atoi(r.URL.Query().Get("size"))
			version, e := strconv.Atoi(r.URL.Query().Get("version"))
			if err != nil || e != nil {
				problem(w, 400, "invalid thumbnail recipe")
				return
			}
			data, err := p.Image(strings.TrimPrefix(path, "/thumb/"), size, version)
			if err != nil {
				problem(w, 400, err.Error())
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			if _, err := w.Write(data); err != nil {
				logResponseWriteError("write prototype thumbnail", err)
			}
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != http.MethodPost {
		problem(w, 405, "GET or POST required")
		return
	}
	switch path {
	case "/checkpoint":
		if !l.desktop || !p.Smoke {
			http.NotFound(w, r)
			return
		}
		var input struct {
			Stage string `json:"stage"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.Stage == "" || len(input.Stage) > 100 {
			problem(w, 400, "invalid grid checkpoint")
			return
		}
		slog.Info("native grid checkpoint", "stage", input.Stage)
		reply(w, 200, struct {
			Accepted bool `json:"accepted"`
		}{true})
		return
	case "/selection":
		var input prototype.Select
		if !decode(w, r, &input) {
			return
		}
		ids, err := p.Select(session.csrf, input)
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, 200, struct {
			IDs []string `json:"ids"`
		}{ids})
		return
	case "/album":
		var input struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := p.AddAlbum(session.csrf, input.ID); err != nil {
			problem(w, 400, err.Error())
			return
		}
	case "/files":
		var input struct {
			Names []string `json:"names"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := p.Files(input.Names, "file intent"); err != nil {
			problem(w, 400, err.Error())
			return
		}
	case "/tick":
		if !decode(w, r, &struct{}{}) {
			return
		}
		p.Tick()
	case "/report":
		var report GridReport
		if !decode(w, r, &report) {
			return
		}
		err := report.Validate(p.Info().Count)
		if err != nil {
			problem(w, 422, err.Error())
		} else {
			reply(w, 200, struct {
				Accepted bool `json:"accepted"`
			}{true})
		}
		if l.desktop && p.Smoke {
			h.mu.Lock()
			action := h.actions.GridResult
			h.mu.Unlock()
			if action != nil {
				go action(report, err)
			}
		}
		return
	case "/choose":
		if !l.desktop {
			http.NotFound(w, r)
			return
		}
		if !decode(w, r, &struct{}{}) {
			return
		}
		h.mu.Lock()
		action := h.actions.ChooseFiles
		h.mu.Unlock()
		if action == nil {
			problem(w, 409, "native file chooser is unavailable")
			return
		}
		reply(w, 202, p.Info())
		go action()
	default:
		http.NotFound(w, r)
		return
	}
	h.mu.Lock()
	h.changedLocked()
	h.mu.Unlock()
	reply(w, 200, p.Info())
}
