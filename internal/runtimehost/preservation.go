package runtimehost

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
)

type BackupCommand struct {
	Consent    bool `json:"consent"`
	Biometrics bool `json:"biometrics"`
}
type PreservationDTO struct {
	ID       string   `json:"id"`
	Manifest string   `json:"manifest"`
	Warnings []string `json:"warnings"`
}
type BackupVerifyCommand struct {
	ID string `json:"id"`
}
type BackupVerificationDTO struct {
	Library   string   `json:"library"`
	Schema    int      `json:"schema"`
	Members   int      `json:"members"`
	Roots     int      `json:"roots"`
	Journals  int      `json:"journals"`
	Unsettled int      `json:"unsettled"`
	Warnings  []string `json:"warnings"`
}
type SourceVerifyCommand struct {
	Roots []string `json:"roots"`
}
type SourceVerificationDTO struct {
	File     string `json:"file"`
	Root     string `json:"root"`
	Path     string `json:"path"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	State    string `json:"state"`
}
type SourceVerificationsDTO struct {
	Samples []SourceVerificationDTO `json:"samples"`
}

func (h *Host) preservationService() *preservation.Service {
	h.preservationOnce.Do(func() {
		h.preservation = &preservation.Service{Store: h.store, Library: h.root, WithStateLock: func(ctx context.Context, fn func() error) error {
			h.uploadMu.Lock()
			defer h.uploadMu.Unlock()
			if h.ai != nil {
				return h.ai.WithBackupState(ctx, fn)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return fn()
		}}
	})
	return h.preservation
}
func (h *Host) Preservation() *preservation.Service { return h.preservationService() }
func (l *listener) preservationRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Preservation unavailable")
		return
	}
	service := l.host.preservationService()
	route := strings.TrimPrefix(r.URL.Path, "/api/v1/preservation/")
	if route == "artifacts" || route == "delete" {
		l.preservationArtifacts(w, r, route)
		return
	}
	if route == "exports" || strings.HasPrefix(route, "exports/") {
		l.portableRequest(w, r)
		return
	}
	if r.Method == "POST" && route == "verify" && r.URL.RawQuery == "" {
		var in BackupVerifyCommand
		if !decode(w, r, &in) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		out, err := service.VerifyBackup(ctx, in.ID)
		if err != nil {
			slog.Warn("private backup verification failed", "error", err)
			l.portableProblem(w, err)
			return
		}
		reply(w, 200, BackupVerificationDTO{out.Library, out.Schema, out.Members, out.Roots, out.Journals, out.Unsettled, out.Warnings})
		return
	}
	if r.Method == "POST" && route == "verify-sources" && r.URL.RawQuery == "" {
		var in SourceVerifyCommand
		if !decode(w, r, &in) {
			return
		}
		ids := []catalog.ID{}
		for _, value := range in.Roots {
			id, err := catalog.ParseID(value)
			if err != nil {
				problem(w, 400, "Invalid verification root ID")
				return
			}
			ids = append(ids, id)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		samples, err := service.VerifySources(ctx, ids)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := SourceVerificationsDTO{Samples: []SourceVerificationDTO{}}
		for _, sample := range samples {
			out.Samples = append(out.Samples, SourceVerificationDTO{string(sample.File), string(sample.Root), sample.Path, sample.Expected, sample.Actual, sample.State})
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "POST" && route == "backup" && r.URL.RawQuery == "" {
		var in BackupCommand
		if !decode(w, r, &in) {
			return
		}
		select {
		case l.host.planSlots <- struct{}{}:
			defer func() { <-l.host.planSlots }()
		default:
			problem(w, 503, "Preservation work is busy")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		out, err := service.Backup(ctx, preservation.BackupOptions{Consent: in.Consent, Biometrics: in.Biometrics})
		if err != nil {
			slog.Warn("private backup failed", "error", err)
			l.organizationProblem(w, err)
			return
		}
		respondPreservation(w, out.ID, out.Manifest)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(route, "backups/") && r.URL.RawQuery == "" {
		file, err := service.OpenBackup(strings.TrimPrefix(route, "backups/"))
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		defer func() {
			if err := file.Close(); err != nil {
				slog.Warn("close backup download", "error", err)
			}
		}()
		info, err := file.Stat()
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="piclib-private-backup.tar.gz"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "piclib-private-backup.tar.gz", info.ModTime(), file)
		return
	}
	problem(w, 404, "Preservation route not found")
}
func respondPreservation(w http.ResponseWriter, id string, manifest preservation.Manifest) {
	data, err := json.Marshal(manifest)
	if err != nil {
		problem(w, 500, "Preservation manifest unavailable")
		return
	}
	reply(w, 200, PreservationDTO{ID: id, Manifest: string(data), Warnings: manifest.Warnings})
}
