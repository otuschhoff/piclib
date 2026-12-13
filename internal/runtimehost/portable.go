package runtimehost

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
)

type PortableExportCommand struct {
	RequestID               string   `json:"requestId"`
	Photos                  []string `json:"photos"`
	Scope                   string   `json:"scope"`
	Versions                []string `json:"versions"`
	Comments                bool     `json:"comments"`
	History                 bool     `json:"history"`
	Location                bool     `json:"location"`
	People                  bool     `json:"people"`
	Albums                  bool     `json:"albums"`
	Relationships           bool     `json:"relationships"`
	Tags                    bool     `json:"tags"`
	Sidecars                bool     `json:"sidecars"`
	OriginalMetadataConsent bool     `json:"originalMetadataConsent"`
}
type PortableExportDTO struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	Jobs     []JobDTO `json:"jobs"`
	Warnings []string `json:"warnings"`
}
type PortableResumeCommand struct {
	OriginalMetadataConsent bool `json:"originalMetadataConsent"`
}

func portableDTO(status preservation.ExportStatus) PortableExportDTO {
	out := PortableExportDTO{ID: status.ID, State: status.State, Jobs: []JobDTO{}, Warnings: status.Warnings}
	for _, job := range status.Jobs {
		out.Jobs = append(out.Jobs, jobDTO(job))
	}
	return out
}
func (l *listener) portableProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		problem(w, 404, "Preservation artifact not found")
		return
	}
	if errors.Is(err, catalog.ErrInvariant) {
		l.organizationProblem(w, err)
		return
	}
	l.jobProblem(w, err)
}
func (l *listener) portableRequest(w http.ResponseWriter, r *http.Request) {
	service := l.host.preservationService()
	route := strings.TrimPrefix(r.URL.Path, "/api/v1/preservation/exports")
	if r.URL.RawQuery != "" {
		problem(w, 400, "Portable export queries unsupported")
		return
	}
	if r.Method == "POST" && route == "" {
		if l.host.jobs == nil {
			problem(w, 503, "Durable export scheduler unavailable")
			return
		}
		var in PortableExportCommand
		if !decode(w, r, &in) {
			return
		}
		options := preservation.ExportOptions{ID: in.RequestID, OriginalMetadataConsent: in.OriginalMetadataConsent, Sidecars: in.Sidecars, Catalog: catalog.PortableExportOptions{PayloadScope: catalog.PortablePayloadScope(in.Scope), IncludeComments: in.Comments, IncludeHistory: in.History, IncludeLocation: in.Location, IncludePeople: in.People, IncludeAlbums: in.Albums, IncludeRelationships: in.Relationships, IncludeTags: in.Tags}}
		for _, value := range in.Photos {
			id, err := catalog.ParseID(value)
			if err != nil {
				problem(w, 400, "Invalid export photo ID")
				return
			}
			options.Catalog.Photos = append(options.Catalog.Photos, id)
		}
		for _, value := range in.Versions {
			id, err := catalog.ParseID(value)
			if err != nil {
				problem(w, 400, "Invalid export version ID")
				return
			}
			options.Catalog.Versions = append(options.Catalog.Versions, id)
		}
		status, err := service.StartExport(r.Context(), options)
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		l.host.jobs.Notify()
		reply(w, 200, portableDTO(status))
		return
	}
	parts := strings.Split(strings.TrimPrefix(route, "/"), "/")
	if r.Method == "POST" && len(parts) == 2 && parts[1] == "resume" {
		if l.host.jobs == nil {
			problem(w, 503, "Durable export scheduler unavailable")
			return
		}
		var input PortableResumeCommand
		if !decode(w, r, &input) {
			return
		}
		out, err := service.ResumeExport(r.Context(), parts[0], input.OriginalMetadataConsent)
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		l.host.jobs.Notify()
		reply(w, 200, portableDTO(out))
		return
	}
	if r.Method == "GET" && len(parts) == 1 && parts[0] != "" {
		status, err := service.ExportStatus(r.Context(), parts[0])
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		reply(w, 200, portableDTO(status))
		return
	}
	if r.Method == "GET" && len(parts) == 2 && parts[1] == "download" {
		file, err := service.OpenExport(r.Context(), parts[0])
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		defer func() {
			if err := file.Close(); err != nil {
				slog.Warn("close portable download", "error", err)
			}
		}()
		info, err := file.Stat()
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="piclib-portable.tar.gz"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "piclib-portable.tar.gz", info.ModTime(), file)
		return
	}
	problem(w, 404, "Portable export route not found")
}
