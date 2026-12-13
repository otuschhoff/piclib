package runtimehost

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

type ScanCommand struct {
	RootID               string `json:"rootId"`
	RequestKey           string `json:"requestKey"`
	ForceHash            bool   `json:"forceHash"`
	RepairDeviceChanges  bool   `json:"repairDeviceChanges"`
	ExpectedRootRevision string `json:"expectedRootRevision"`
}
type ScanDTO struct {
	ID                string `json:"id"`
	RootID            string `json:"rootId"`
	State             string `json:"state"`
	Error             string `json:"error"`
	Revision          string `json:"revision"`
	InventoryComplete bool   `json:"inventoryComplete"`
	Discovered        int64  `json:"discovered"`
	Pending           int64  `json:"pending"`
	Ready             int64  `json:"ready"`
	Cataloged         int64  `json:"cataloged"`
	Unchanged         int64  `json:"unchanged"`
	Review            int64  `json:"review"`
	Failed            int64  `json:"failed"`
	Ignored           int64  `json:"ignored"`
}
type ScanList struct {
	Scans []ScanDTO `json:"scans"`
}
type DiscoveryDTO struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	SHA256   string `json:"sha256"`
	Error    string `json:"error"`
	FileID   string `json:"fileId"`
	Revision string `json:"revision"`
	Attempts int64  `json:"attempts"`
}
type DiscoveryPage struct {
	Items     []DiscoveryDTO `json:"items"`
	NextAfter string         `json:"nextAfter"`
}
type ResolveCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
	TargetFileID     string `json:"targetFileId"`
	AsNew            bool   `json:"asNew"`
}
type FileDTO struct {
	ID             string   `json:"id"`
	RootID         string   `json:"rootId"`
	Path           string   `json:"path"`
	Status         string   `json:"status"`
	Revision       string   `json:"revision"`
	SourceRevision string   `json:"sourceRevision"`
	SHA256         string   `json:"sha256"`
	Format         string   `json:"format"`
	Width          int64    `json:"width"`
	Height         int64    `json:"height"`
	Metadata       string   `json:"metadata"`
	Warnings       []string `json:"warnings"`
}
type FileList struct {
	Files []FileDTO `json:"files"`
}

func (h *Host) SetScanner(scanner *scanning.Service) { h.scanner = scanner }
func scanDTO(r catalog.Scan) ScanDTO {
	return ScanDTO{string(r.JobID), string(r.RootID), r.State, r.Error, strconv.FormatInt(r.Revision, 10), r.InventoryComplete, r.Discovered, r.Pending, r.Ready, r.Cataloged, r.Unchanged, r.Review, r.Failed, r.Ignored}
}
func (l *listener) scansRequest(w http.ResponseWriter, r *http.Request) {
	s := l.host.scanner
	if s == nil {
		problem(w, 503, "Scanner unavailable")
		return
	}
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	bad := func() { problem(w, 400, "Invalid scan command or query") }
	if queryErr != nil {
		bad()
		return
	}
	if r.Method == "POST" {
		if len(query) > 0 {
			bad()
			return
		}
		if r.URL.Path == "/api/v1/scans/start" {
			var command ScanCommand
			if !decode(w, r, &command) {
				return
			}
			id, err := catalog.ParseID(command.RootID)
			if err != nil {
				bad()
				return
			}
			var job catalog.Job
			if command.RepairDeviceChanges {
				revision, revisionErr := jobRevision(command.ExpectedRootRevision)
				if revisionErr != nil {
					bad()
					return
				}
				job, err = s.StartDeviceRepair(r.Context(), id, command.RequestKey, revision)
			} else {
				job, err = s.Start(r.Context(), id, command.RequestKey, command.ForceHash)
			}
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			reply(w, 200, jobDTO(job))
			return
		}
		if len(parts) == 4 && parts[0] == "scans" && parts[1] == "entries" && parts[3] == "resolve" {
			id, err := catalog.ParseID(parts[2])
			if err != nil {
				bad()
				return
			}
			var command ResolveCommand
			if !decode(w, r, &command) {
				return
			}
			revision, err := jobRevision(command.ExpectedRevision)
			if err != nil {
				bad()
				return
			}
			var target catalog.ID
			if !command.AsNew {
				target, err = catalog.ParseID(command.TargetFileID)
				if err != nil {
					bad()
					return
				}
			} else if command.TargetFileID != "" {
				bad()
				return
			}
			if _, err := s.Resolve(r.Context(), id, target, revision, command.AsNew); err != nil {
				l.jobProblem(w, err)
				return
			}
			reply(w, 200, OK{true})
			return
		}
		problem(w, 404, "Scan command not found")
		return
	}
	if r.Method != "GET" {
		problem(w, 405, "GET or POST required")
		return
	}
	if len(parts) == 1 && parts[0] == "scans" {
		if len(query) > 0 {
			bad()
			return
		}
		runs, err := s.Store.Scans(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		result := ScanList{Scans: make([]ScanDTO, 0, len(runs))}
		for _, run := range runs {
			result.Scans = append(result.Scans, scanDTO(run))
		}
		reply(w, 200, result)
		return
	}
	if len(parts) == 3 && parts[0] == "scans" && parts[2] == "entries" {
		id, err := catalog.ParseID(parts[1])
		if err != nil {
			bad()
			return
		}
		var after catalog.ID
		for key, values := range query {
			if key != "after" || len(values) != 1 {
				bad()
				return
			}
		}
		if query.Get("after") != "" {
			after, err = catalog.ParseID(query.Get("after"))
			if err != nil {
				bad()
				return
			}
		}
		if _, err := s.Store.Scan(r.Context(), id); err != nil {
			l.jobProblem(w, err)
			return
		}
		items, err := s.Store.Discoveries(r.Context(), id, after, "")
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		result := DiscoveryPage{Items: make([]DiscoveryDTO, 0, len(items))}
		if len(items) > 100 {
			items = items[:100]
			result.NextAfter = string(items[len(items)-1].ID)
		}
		for _, item := range items {
			file := ""
			if item.FileID != nil {
				file = string(*item.FileID)
			}
			result.Items = append(result.Items, DiscoveryDTO{string(item.ID), item.Path, item.Kind, item.State, item.SHA256, item.Error, file, strconv.FormatInt(item.Revision, 10), int64(item.Attempts)})
		}
		reply(w, 200, result)
		return
	}
	if len(parts) == 4 && parts[0] == "library" && parts[1] == "photos" && parts[3] == "files" {
		if len(query) > 0 {
			bad()
			return
		}
		id, err := catalog.ParseID(parts[2])
		if err != nil {
			bad()
			return
		}
		photo, err := s.Store.Photo(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if photo.Deleted {
			problem(w, 404, "Photo unavailable")
			return
		}
		files, err := s.Store.PhotoFiles(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		result := FileList{Files: make([]FileDTO, 0, len(files))}
		for _, file := range files {
			status := file.Status
			root, err := s.Store.AuthorizedRoot(r.Context(), file.RootID)
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			if !root.Active {
				status = "revoked"
			} else if err := root.Source.Available(); err != nil {
				status = source.Classify(err).Code
			} else if signature, err := root.Source.Inspect(file.RelativePath); err != nil {
				status = source.Classify(err).Code
			} else if !source.Matches(signature, file.Signature) {
				status = "source_changed"
			}
			warnings := file.Extraction.Warnings
			if warnings == nil {
				warnings = []string{}
			}
			result.Files = append(result.Files, FileDTO{string(file.ID), string(file.RootID), file.RelativePath, status, strconv.FormatInt(file.Revision, 10), scanning.SourceRevision(file), file.SHA256, file.Extraction.Format, int64(file.Extraction.Width), int64(file.Extraction.Height), string(file.Extraction.Metadata), warnings})
		}
		reply(w, 200, result)
		return
	}
	if len(parts) == 4 && parts[0] == "media" && parts[1] == "files" && parts[3] == "thumbnail" {
		if len(query) != 1 || len(query["revision"]) != 1 {
			bad()
			return
		}
		id, err := catalog.ParseID(parts[2])
		if err != nil {
			bad()
			return
		}
		thumb, err := s.Thumbnail(r.Context(), id, query.Get("revision"))
		if _, ok := l.authenticate(w, r); !ok {
			return
		}
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if _, ok := l.authenticate(w, r); !ok {
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("ETag", `"`+query.Get("revision")+`"`)
		w.Header().Set("Cache-Control", "private, no-store")
		if thumb.Offline {
			w.Header().Set("X-Piclib-Source-State", "offline")
		}
		if r.Header.Get("If-None-Match") == w.Header().Get("ETag") {
			w.WriteHeader(304)
			return
		}
		w.WriteHeader(200)
		if _, err := w.Write(thumb.JPEG); err != nil {
			slog.Warn("thumbnail response failed", "request_id", w.Header().Get("X-Piclib-Request-ID"), "error", err)
		}
		return
	}
	problem(w, 404, "Scan resource not found")
}
