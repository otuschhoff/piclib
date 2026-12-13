package runtimehost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metasync"
	"github.com/otuschhoff/piclib/internal/orientation"
	"github.com/otuschhoff/piclib/internal/synchronization"
)

type MetadataSyncCommand struct {
	RequestID       string `json:"requestId"`
	File            string `json:"file"`
	JPEG            bool   `json:"jpeg"`
	Description     bool   `json:"description"`
	Rating          bool   `json:"rating"`
	Tags            bool   `json:"tags"`
	Date            bool   `json:"date"`
	Location        bool   `json:"location"`
	Provenance      bool   `json:"provenance"`
	NewFullFilename bool   `json:"newFullFilename"`
	Orientation     bool   `json:"orientation"`
}
type MetadataSyncDTO struct {
	ID              string   `json:"id"`
	Token           string   `json:"token"`
	Target          string   `json:"target"`
	Root            string   `json:"root"`
	OriginalHash    string   `json:"originalHash"`
	ExistingHash    string   `json:"existingHash"`
	NewHash         string   `json:"newHash"`
	NewBytes        string   `json:"newBytes"`
	Current         string   `json:"current"`
	Proposed        string   `json:"proposed"`
	Legacy          string   `json:"legacy"`
	WriteApproved   bool     `json:"writeApproved"`
	ExternalChanged bool     `json:"externalChanged"`
	CatalogChanged  bool     `json:"catalogChanged"`
	JPEG            bool     `json:"jpeg"`
	Orientation     int64    `json:"orientation"`
	Expires         string   `json:"expires"`
	Warnings        []string `json:"warnings"`
}
type MetadataSyncApplyCommand struct {
	ID                 string `json:"id"`
	Token              string `json:"token"`
	Confirmed          bool   `json:"confirmed"`
	ConflictsConfirmed bool   `json:"conflictsConfirmed"`
	JPEGConsent        bool   `json:"jpegConsent"`
	OrientationConsent bool   `json:"orientationConsent"`
}

func (l *listener) metadataSyncProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrInvariant) {
		l.organizationProblem(w, err)
		return
	}
	if errors.Is(err, metasync.ErrUnsupported) || errors.Is(err, metasync.ErrLimit) || errors.Is(err, orientation.ErrUnsupported) || errors.Is(err, orientation.ErrLimit) {
		problemCode(w, 409, "unsupported_metadata_sync", err.Error())
		return
	}
	l.jobProblem(w, err)
}
func (l *listener) metadataSyncRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.store == nil || l.host.operations == nil || l.host.jobs == nil {
		problem(w, 503, "Verified metadata synchronization unavailable")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 404, "Metadata synchronization route not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch strings.TrimPrefix(r.URL.Path, "/api/v1/sync/") {
	case "preview":
		var in MetadataSyncCommand
		if !decode(w, r, &in) {
			return
		}
		id, err := catalog.ParseID(in.File)
		if err != nil {
			problem(w, 400, "Invalid metadata source file ID")
			return
		}
		select {
		case l.host.planSlots <- struct{}{}:
			defer func() { <-l.host.planSlots }()
		default:
			problem(w, 503, "Preview work is busy")
			return
		}
		preview, err := synchronization.PreviewSync(ctx, l.host.store, synchronization.Request{ID: in.RequestID, File: id, JPEG: in.JPEG, Description: in.Description, Rating: in.Rating, Tags: in.Tags, Date: in.Date, Location: in.Location, Provenance: in.Provenance, NewFullFilename: in.NewFullFilename, Orientation: in.Orientation})
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		if err := l.host.store.SaveImportPreview(ctx, preview.Prepared); err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		snapshot, err := digest(preview.Prepared.Plan)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		sessionHash, err := digest(session.token)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		token, err := l.host.signPlan(planToken{Request: preview.Prepared.ID, Snapshot: snapshot, Session: sessionHash, Expires: preview.Prepared.Expires})
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		current, err := json.Marshal(preview.Current)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		proposed, err := json.Marshal(preview.Proposed)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		legacy, err := json.Marshal(preview.Legacy)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		g, f := preview.Prepared.Plan.Metadata, preview.Prepared.Plan.Files[0]
		reply(w, 200, MetadataSyncDTO{ID: preview.Prepared.ID, Token: token, Target: f.Destination, Root: string(preview.Prepared.Plan.Destination.ID), OriginalHash: f.SHA256, ExistingHash: g.ExistingHash, NewHash: g.NewHash, NewBytes: strconv.FormatInt(g.NewBytes, 10), Current: string(current), Proposed: string(proposed), Legacy: string(legacy), WriteApproved: preview.WriteApproved, ExternalChanged: preview.ExternalChanged, CatalogChanged: preview.CatalogChanged, JPEG: g.JPEG, Orientation: int64(g.Orientation), Expires: time.Unix(preview.Prepared.Expires, 0).UTC().Format(time.RFC3339), Warnings: preview.Prepared.Plan.Warnings})
	case "apply":
		var in MetadataSyncApplyCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed || !in.ConflictsConfirmed {
			problem(w, 400, "Explicit exact-target and competing-metadata decisions are required")
			return
		}
		p, err := l.host.store.ImportPreview(ctx, in.ID)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		if p.Plan.Metadata == nil {
			problem(w, 409, "Preview is not a metadata synchronization plan")
			return
		}
		if p.Plan.Metadata.JPEG && !in.JPEGConsent {
			problem(w, 400, "Separate backed-up JPEG container write consent is required")
			return
		}
		if p.Plan.Metadata.Orientation != 0 && !in.OrientationConsent {
			problem(w, 400, "Explicit backed-up original-file orientation consent is required")
			return
		}
		token, err := l.host.parsePlan(in.Token)
		if err != nil {
			problem(w, 409, "Metadata synchronization preview expired or invalid")
			return
		}
		snapshot, err := digest(p.Plan)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		sessionHash, err := digest(session.token)
		if err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		if token.Request != p.ID || token.Session != sessionHash || token.Snapshot != snapshot || token.Expires != p.Expires {
			problem(w, 409, "Metadata approval does not match preview/session")
			return
		}
		if existing, err := l.host.store.Operation(ctx, in.ID); err == nil {
			if existing.Plan.Metadata == nil || existing.RequestHash != p.RequestHash {
				problem(w, 409, "Operation does not match metadata preview")
				return
			}
			reply(w, 200, operationDTO(existing))
			return
		} else if !errorsNotFound(err) {
			l.metadataSyncProblem(w, err)
			return
		}
		if err := synchronization.Recheck(ctx, l.host.store, p); err != nil {
			l.metadataSyncProblem(w, err)
			return
		}
		if !l.active(session) {
			problem(w, 401, "Session ended before metadata approval")
			return
		}
		op, err := l.host.store.CreateOperation(ctx, catalog.Operation{ID: p.ID, RequestHash: p.RequestHash, Mode: "copy", Plan: p.Plan}, p.Revision)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.jobs.Notify()
		reply(w, 200, operationDTO(op))
	default:
		problem(w, 404, "Metadata synchronization route not found")
	}
}
