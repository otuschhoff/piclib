package runtimehost

import (
	"net/http"
	"strconv"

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
	return RootDTO{ID: string(root.ID), Name: jobs.RootName(root), Revision: strconv.FormatInt(root.Revision, 10),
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
