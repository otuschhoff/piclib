package runtimehost

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

type RootManageCommand struct {
	RootID           string `json:"rootId"`
	ExpectedRevision string `json:"expectedRevision"`
	Action           string `json:"action"`
	Confirmed        bool   `json:"confirmed"`
}

type CreateManagedRootCommand struct {
	Path            string `json:"path"`
	CreateIfMissing bool   `json:"createIfMissing"`
	MakeDefault     bool   `json:"makeDefault"`
	ApproveWrites   bool   `json:"approveWrites"`
	Confirmed       bool   `json:"confirmed"`
}

func desktopPathHint(full string) string {
	cleaned := filepath.Clean(full)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if cleaned == home {
			return "~"
		}
		if strings.HasPrefix(cleaned, home+string(filepath.Separator)) {
			return "~" + strings.TrimPrefix(cleaned, home)
		}
	}
	return cleaned
}

func (l *listener) rootDTO(r *http.Request, root catalog.AuthorizedRoot) (RootDTO, error) {
	summary, err := l.host.store.RootSummary(r.Context(), root.ID)
	if err != nil {
		return RootDTO{}, err
	}
	status := "revoked"
	if root.Active {
		status = "available"
		if err := root.Source.Available(); err != nil {
			status = source.Classify(err).Code
		}
	}
	hint := ""
	if l.desktop {
		hint = desktopPathHint(root.Source.Path)
	}
	return RootDTO{ID: string(root.ID), Name: jobs.RootName(root), PathHint: hint, Revision: strconv.FormatInt(root.Revision, 10),
		Active: root.Active, Availability: status, Kind: root.Kind, Default: summary.Default, Forgotten: root.Forgotten,
		Photos: summary.Photos, Files: summary.Files, Bytes: strconv.FormatInt(summary.Bytes, 10), Missing: summary.Missing,
		LastScan: summary.LastScan, ScanState: summary.ScanState, ScanError: summary.ScanError}, nil
}

func (l *listener) manageRoot(w http.ResponseWriter, r *http.Request) {
	var input RootManageCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := catalog.ParseID(input.RootID)
	if err != nil || !input.Confirmed {
		problem(w, 400, "Root ID and explicit confirmation required")
		return
	}
	revision, err := jobRevision(input.ExpectedRevision)
	if err != nil {
		problem(w, 400, "Current root revision required")
		return
	}
	root, err := l.host.store.AuthorizedRoot(r.Context(), id)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if root.Revision != revision {
		problem(w, 409, "Root changed; refresh before approval")
		return
	}
	switch input.Action {
	case "managed", "reference", "default":
		if err = root.Source.Available(); err == nil {
			kind := input.Action
			if kind == "default" {
				kind = "managed"
			}
			err = l.host.store.ConfigureRoot(r.Context(), id, revision, kind, input.Action != "reference")
		}
	case "reconnect":
		if !root.Active {
			_, err = l.host.jobs.Authorize(r.Context(), root.Source.Path)
		}
	case "remove", "forget":
		if root.Kind != "reference" {
			problem(w, 409, "Only unmanaged discoveries can be removed here")
			return
		}
		if root.Active {
			err = l.host.jobs.Revoke(r.Context(), id, revision)
			revision++
		}
		if err == nil && input.Action == "forget" {
			err = l.host.store.ForgetDiscovery(r.Context(), id, revision)
		}
	case "pause":
		var scan catalog.Job
		scan, err = l.host.store.ActiveScanJob(r.Context(), id)
		if err == nil {
			err = l.host.jobs.Control(r.Context(), scan.ID, scan.Revision, false)
		}
	default:
		problem(w, 400, "Unknown root management action")
		return
	}
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, OK{true})
}

func (l *listener) createManagedRoot(w http.ResponseWriter, r *http.Request) {
	if !l.desktop {
		problem(w, 404, "Native managed folder setup is only available in the desktop app")
		return
	}
	if l.host.jobs == nil || l.host.store == nil {
		problem(w, 503, "Source authorization unavailable")
		return
	}
	var input CreateManagedRootCommand
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirmed {
		problem(w, 400, "Explicit confirmation required to set up a managed folder")
		return
	}
	raw := strings.TrimSpace(input.Path)
	if strings.HasPrefix(raw, "~/") || raw == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			problem(w, 400, "Could not resolve home directory for ~ path")
			return
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, raw[2:])
		}
	}
	if raw == "" || !utf8.ValidString(raw) || len(raw) > 4096 || strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) {
		problem(w, 400, "An absolute folder path is required")
		return
	}
	cleaned := filepath.Clean(raw)
	info, statErr := os.Stat(cleaned)
	if statErr != nil {
		if !os.IsNotExist(statErr) {
			l.jobProblem(w, statErr)
			return
		}
		if !input.CreateIfMissing {
			problem(w, 400, "Folder does not exist; create it first or enable 'Create this folder on disk'")
			return
		}
		if err := os.MkdirAll(cleaned, 0o700); err != nil {
			l.jobProblem(w, err)
			return
		}
	} else if !info.IsDir() {
		problem(w, 400, "Path exists and is not a directory")
		return
	}
	root, err := l.host.jobs.Authorize(r.Context(), cleaned)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if err := l.host.store.ConfigureRoot(r.Context(), root.ID, root.Revision, "managed", input.MakeDefault); err != nil {
		l.jobProblem(w, err)
		return
	}
	root, err = l.host.store.AuthorizedRoot(r.Context(), root.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if input.ApproveWrites {
		if err := l.host.store.SetWriteAuthority(r.Context(), root.ID, root.Revision, true); err != nil {
			l.jobProblem(w, err)
			return
		}
	}
	out, err := l.rootDTO(r, root)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, out)
}
