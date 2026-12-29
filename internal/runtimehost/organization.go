package runtimehost

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/organize"
	"github.com/otuschhoff/piclib/internal/source"
)

type OrganizationCommand struct {
	Photos        []string `json:"photos"`
	Files         []string `json:"files"`
	RootID        string   `json:"rootId"`
	Prefix        string   `json:"prefix"`
	LabelOriginal bool     `json:"labelOriginal"`
	Token         string   `json:"token"`
}
type OrganizationItem struct {
	PhotoID            string   `json:"photoId"`
	VersionID          string   `json:"versionId"`
	RepresentationID   string   `json:"representationId"`
	FileID             string   `json:"fileId"`
	RootID             string   `json:"rootId"`
	Source             string   `json:"source"`
	Destination        string   `json:"destination"`
	SidecarSource      string   `json:"sidecarSource"`
	SidecarDestination string   `json:"sidecarDestination"`
	SidecarSignature   string   `json:"sidecarSignature"`
	SidecarSHA256      string   `json:"sidecarSha256"`
	Bytes              string   `json:"bytes"`
	SidecarBytes       string   `json:"sidecarBytes"`
	Signature          string   `json:"signature"`
	SHA256             string   `json:"sha256"`
	Precision          string   `json:"precision"`
	Warnings           []string `json:"warnings"`
	Errors             []string `json:"errors"`
	ReuseFileID        string   `json:"reuseFileId"`
	AlreadyInPlace     bool     `json:"alreadyInPlace"`
}
type OrganizationResult struct {
	Token           string             `json:"token"`
	Revision        string             `json:"revision"`
	RequiredBytes   string             `json:"requiredBytes"`
	AvailableBytes  string             `json:"availableBytes"`
	DestinationRoot string             `json:"destinationRoot"`
	Expires         string             `json:"expires"`
	ReadOnly        bool               `json:"readOnly"`
	CanApply        bool               `json:"canApply"`
	Errors          []string           `json:"errors"`
	Warnings        []string           `json:"warnings"`
	Items           []OrganizationItem `json:"items"`
}
type planToken struct {
	Request, Snapshot, Session string
	Expires                    int64
}

func digest(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
func (h *Host) signPlan(value planToken) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write([]byte("organization-v1:"))
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
func (h *Host) parsePlan(token string) (value planToken, err error) {
	if len(token) > 4096 {
		return value, fmt.Errorf("invalid preview token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return value, fmt.Errorf("invalid preview token")
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return value, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return value, err
	}
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write([]byte("organization-v1:"))
	mac.Write(data)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return value, fmt.Errorf("invalid preview signature")
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return value, err
	}
	if value.Expires <= time.Now().Unix() {
		return value, fmt.Errorf("preview expired")
	}
	return value, nil
}
func (l *listener) organizationRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if r.URL.Path == "/api/v1/organization/apply" {
		l.applyOrganization(w, r, session)
		return
	}
	if l.host.scanner == nil || l.host.store == nil {
		problem(w, 503, "Production planning unavailable")
		return
	}
	recheck := r.URL.Path == "/api/v1/organization/recheck"
	if r.URL.Path != "/api/v1/organization/preview" && !recheck {
		problem(w, 404, "Organization is preview-only; no Apply route exists")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Organization queries unsupported")
		return
	}
	var input OrganizationCommand
	if !decode(w, r, &input) {
		return
	}
	if len(input.Photos) == 0 || len(input.Photos) > 10000 {
		problem(w, 400, "Select 1-10000 photos")
		return
	}
	ids := make([]catalog.ID, 0, len(input.Photos))
	seen := map[catalog.ID]bool{}
	for _, text := range input.Photos {
		id, err := catalog.ParseID(text)
		if err != nil || seen[id] {
			problem(w, 400, "Invalid or duplicate photo ID")
			return
		}
		ids = append(ids, id)
		seen[id] = true
	}
	root, err := catalog.ParseID(input.RootID)
	if err != nil {
		problem(w, 400, "Invalid destination root ID")
		return
	}
	if input.Prefix != "" {
		if err := source.Relative(input.Prefix); err != nil {
			problem(w, 400, "Unsafe relative destination prefix")
			return
		}
	}
	token := input.Token
	input.Token = ""
	slices.Sort(input.Photos)
	slices.Sort(input.Files)
	requestHash, err := digest(input)
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	sessionHash, _ := digest(session.token)
	var previous planToken
	if recheck {
		previous, err = l.host.parsePlan(token)
		if err != nil || previous.Request != requestHash || previous.Session != sessionHash {
			problem(w, 409, "Preview is expired, changed, or belongs to another session; generate a new preview")
			return
		}
	} else if token != "" {
		problem(w, 400, "New previews must not supply a token")
		return
	}
	select {
	case l.host.planSlots <- struct{}{}:
		defer func() { <-l.host.planSlots }()
	default:
		problem(w, 429, "Two organization previews are already running")
		return
	}
	deadline := time.Now().Add(120 * time.Second)
	if !session.expires.IsZero() && session.expires.Before(deadline) {
		deadline = session.expires
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	go func() {
		select {
		case <-session.revoked:
			cancel()
		case <-ctx.Done():
		}
	}()
	out, snapshotHash, err := l.buildOrganization(ctx, ids, root, input)
	if !l.active(session) {
		problem(w, 401, "Session ended during preview")
		return
	}
	if err != nil {
		var failure *source.Failure
		var pathError *os.PathError
		var errno syscall.Errno
		if recheck && (errors.Is(err, catalog.ErrConflict) || errors.Is(err, catalog.ErrNotFound) || errors.Is(err, catalog.ErrPlanningInput) || errors.As(err, &failure) || errors.As(err, &pathError) || errors.As(err, &errno)) {
			problem(w, 409, "Preview is stale or no longer inspectable; generate a new preview")
		} else if errors.Is(err, catalog.ErrPlanningInput) {
			problem(w, 400, err.Error())
		} else {
			l.jobProblem(w, err)
		}
		return
	}
	if recheck && previous.Snapshot != snapshotHash {
		problem(w, 409, "Preview is stale: catalog, policy, grants, source/sidecar signatures, or destination changed; generate a new preview")
		return
	}
	expires := time.Now().Add(10 * time.Minute)
	if recheck {
		expires = time.Unix(previous.Expires, 0)
	}
	out.Token, err = l.host.signPlan(planToken{requestHash, snapshotHash, sessionHash, expires.Unix()})
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	out.Expires = expires.UTC().Format(time.RFC3339)
	reply(w, 200, out)
}
func (l *listener) buildOrganization(ctx context.Context, ids []catalog.ID, destination catalog.ID, input OrganizationCommand) (out OrganizationResult, fingerprint string, result error) {
	out = OrganizationResult{Items: []OrganizationItem{}, Errors: []string{}, Warnings: []string{
		"Preview only — nothing has been copied, moved, or changed on disk yet.",
		"Size estimate assumes a full copy; same-volume APFS clones use almost no extra space.",
		"Edits made in Piclib stay in the catalog; existing XMP sidecars are copied as-is without overwriting them.",
	}}
	store := l.host.store
	snapshot, err := store.PlanningSnapshot(ctx, ids)
	if err != nil {
		return out, "", err
	}
	grants := map[catalog.ID]catalog.AuthorizedRoot{}
	grant := func(id catalog.ID) (catalog.AuthorizedRoot, error) {
		if g, ok := grants[id]; ok {
			return g, nil
		}
		g, err := store.AuthorizedRoot(ctx, id)
		if err == nil {
			grants[id] = g
		}
		return g, err
	}
	dest, err := grant(destination)
	if err != nil {
		return out, "", err
	}
	if !dest.Active {
		return out, "", catalog.ErrConflict
	}
	if dest.Kind != "managed" {
		return out, "", catalog.ErrUnmanaged
	}
	if err := dest.Source.Available(); err != nil {
		return out, "", err
	}
	files := make([]organize.File, 0, len(snapshot.Files))
	issues := map[catalog.ID][]string{}
	selectedFiles := map[catalog.ID]bool{}
	if len(input.Files) > 20000 {
		return out, "", fmt.Errorf("%w: select at most 20000 file instances", catalog.ErrPlanningInput)
	}
	for _, text := range input.Files {
		id, err := catalog.ParseID(text)
		if err != nil || selectedFiles[id] {
			return out, "", fmt.Errorf("%w: invalid or repeated file selection", catalog.ErrPlanningInput)
		}
		selectedFiles[id] = true
	}
	reused := map[catalog.ID]catalog.ObservedFile{}
	foundFiles := 0
	for _, f := range snapshot.Files {
		if len(selectedFiles) > 0 && !selectedFiles[f.ID] {
			continue
		}
		foundFiles++
		if err := ctx.Err(); err != nil {
			return out, "", err
		}
		file := organize.File{Photo: f.Photo, Version: f.Version, Representation: f.Representation, ID: f.ID, Root: f.Root, VersionNumber: f.VersionNumber, Description: f.Description, Path: f.Path, Format: f.Format, SHA256: f.SHA256, Revision: f.Revision, Signature: f.Signature, Date: f.Date, DateIssue: f.DateIssue}
		g, err := grant(f.Root)
		if err != nil {
			return out, "", err
		}
		currentGrant, err := store.AuthorizedRoot(ctx, f.Root)
		if err != nil {
			return out, "", err
		}
		if currentGrant != g {
			return out, "", catalog.ErrConflict
		}
		if !g.Active || f.Status != "present" || len(f.SHA256) != 64 {
			issues[f.ID] = append(issues[f.ID], "Source is revoked, unavailable, or lacks a verified scan observation; rescan before planning")
		} else {
			actual, err := g.Source.Inspect(f.Path)
			if err != nil {
				issues[f.ID] = append(issues[f.ID], "Source inspection: "+source.Classify(err).Code)
			} else if !source.Matches(actual, f.Signature) {
				issues[f.ID] = append(issues[f.ID], "Source signature changed; rescan before planning")
			} else {
				sidecar, sideIssues, err := g.Source.PlanSidecars(ctx, f.Path)
				if err != nil {
					message := "Sidecar discovery: " + source.Classify(err).Code
					if source.Classify(err).Code == "sidecar_directory_entry_limit" {
						message += " (more than 10000 sibling entries; use a smaller source folder)"
					}
					issues[f.ID] = append(issues[f.ID], message)
				} else {
					issues[f.ID] = append(issues[f.ID], sideIssues...)
					if sidecar != nil {
						file.Sidecar = &organize.Sidecar{Path: sidecar.Path, Signature: sidecar.Signature}
					}
				}
			}
		}
		files = append(files, file)
		if g.Kind == "reference" && len(issues[f.ID]) == 0 {
			instances, err := store.PhotoFiles(ctx, f.Photo)
			if err != nil {
				return out, "", err
			}
			for _, candidate := range instances {
				if candidate.RootID != destination || candidate.RepresentationID != f.Representation || candidate.Status != "present" || candidate.SHA256 != f.SHA256 || candidate.SizeBytes != f.Signature.Size {
					continue
				}
				if err := verifyObserved(ctx, dest.Source, candidate); err != nil {
					return out, "", fmt.Errorf("%w: managed keeper changed; rescan before import: %v", catalog.ErrConflict, err)
				}
				original, err := store.ObservedFile(ctx, f.ID)
				if err != nil {
					return out, "", err
				}
				if err := verifyObserved(ctx, g.Source, original); err != nil {
					return out, "", err
				}
				if file.Sidecar != nil {
					target := candidate.RelativePath + ".xmp"
					sig, err := dest.Source.Inspect(target)
					if err != nil {
						return out, "", fmt.Errorf("%w: managed sidecar missing; review metadata before reuse", catalog.ErrConflict)
					}
					from, err := (&source.Verifier{}).Verify(ctx, g.Source, file.Sidecar.Path, file.Sidecar.Signature, nil)
					if err != nil {
						return out, "", err
					}
					to, err := (&source.Verifier{}).Verify(ctx, dest.Source, target, sig, nil)
					if err != nil {
						return out, "", err
					}
					if from.SHA256 != to.SHA256 {
						return out, "", fmt.Errorf("%w: unmanaged and managed XMP differ; review metadata before reuse", catalog.ErrConflict)
					}
				}
				reused[f.ID] = candidate
				break
			}
		}
	}
	if len(selectedFiles) > 0 && foundFiles != len(selectedFiles) {
		return out, "", fmt.Errorf("%w: file selection no longer belongs to selected photos", catalog.ErrPlanningInput)
	}
	plan, err := organize.Build(files, organize.Options{Prefix: input.Prefix, BaseBytes: len(dest.Source.Path) + 1, NameBytes: 255, PathBytes: 1023, LabelOriginal: input.LabelOriginal})
	if err != nil {
		return out, "", fmt.Errorf("%w: %w", catalog.ErrPlanningInput, err)
	}
	paths := []string{}
	alreadyInPlace := map[catalog.ID]bool{}
	for i := range plan.Items {
		item := &plan.Items[i]
		if candidate, ok := reused[item.File.ID]; ok {
			plan.RequiredBytes -= item.File.Signature.Size
			if item.File.Sidecar != nil {
				plan.RequiredBytes -= item.File.Sidecar.Signature.Size
			}
			item.Destination = candidate.RelativePath
			if item.File.Sidecar != nil {
				item.SidecarDestination = candidate.RelativePath + ".xmp"
			}
			continue
		}
		sameSidecar := item.File.Sidecar == nil || item.SidecarDestination == item.File.Sidecar.Path
		if item.File.Root == destination && item.Destination != "" && item.Destination == item.File.Path && sameSidecar && len(issues[item.File.ID]) == 0 && len(item.Errors) == 0 {
			alreadyInPlace[item.File.ID] = true
			plan.RequiredBytes -= item.File.Signature.Size
			if item.File.Sidecar != nil {
				plan.RequiredBytes -= item.File.Sidecar.Signature.Size
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, "", err
		}
		if item.Destination != "" {
			paths = append(paths, item.Destination)
		}
		if item.SidecarDestination != "" {
			paths = append(paths, item.SidecarDestination)
		}
	}
	currentDestination, err := store.AuthorizedRoot(ctx, destination)
	if err != nil {
		return out, "", err
	}
	if currentDestination != dest {
		return out, "", catalog.ErrConflict
	}
	state, err := dest.Source.InspectDestination(ctx, paths)
	if err != nil {
		return out, "", err
	}
	if state.ReadOnly {
		out.Errors = append(out.Errors, "Destination volume is read-only")
	}
	if plan.RequiredBytes > state.AvailableBytes {
		out.Errors = append(out.Errors, "Insufficient currently available destination space")
	}
	for _, item := range plan.Items {
		signature, err := json.Marshal(item.File.Signature)
		if err != nil {
			return out, "", err
		}
		dto := OrganizationItem{PhotoID: string(item.File.Photo), VersionID: string(item.File.Version), RepresentationID: string(item.File.Representation), FileID: string(item.File.ID), RootID: string(item.File.Root), Source: item.File.Path, Destination: item.Destination, SidecarDestination: item.SidecarDestination, Signature: string(signature), SHA256: item.File.SHA256, Precision: item.File.Date.Precision, Warnings: item.Warnings, Errors: append(item.Errors, issues[item.File.ID]...)}
		if candidate, ok := reused[item.File.ID]; ok {
			dto.ReuseFileID = string(candidate.ID)
			dto.Warnings = append(dto.Warnings, "Already managed: reuse verified content within the same representation. No photo, metadata or file is merged or overwritten.")
		}
		if alreadyInPlace[item.File.ID] {
			dto.AlreadyInPlace = true
			dto.Warnings = append(dto.Warnings, "Already at this exact destination path; skipped automatically.")
		}
		if item.File.Sidecar != nil {
			dto.SidecarSource = item.File.Sidecar.Path
			data, err := json.Marshal(item.File.Sidecar.Signature)
			if err != nil {
				return out, "", err
			}
			dto.SidecarSignature = string(data)
			verified, err := (&source.Verifier{}).Verify(ctx, grants[item.File.Root].Source, item.File.Sidecar.Path, item.File.Sidecar.Signature, nil)
			if err != nil {
				return out, "", err
			}
			dto.SidecarSHA256 = verified.SHA256
			dto.SidecarBytes = strconv.FormatInt(item.File.Sidecar.Signature.Size, 10)
		}
		dto.Bytes = strconv.FormatInt(item.File.Signature.Size, 10)
		if !alreadyInPlace[item.File.ID] {
			for _, p := range []string{item.Destination, item.SidecarDestination} {
				if p == "" {
					continue
				}
				if slices.Contains(state.Collisions, p) {
					dto.Errors = append(dto.Errors, "Existing case/Unicode-equivalent destination: "+p)
				}
				for _, issue := range state.Issues {
					if issue.Path == p {
						dto.Errors = append(dto.Errors, issue.Code)
					}
				}
			}
		}
		out.Items = append(out.Items, dto)
	}
	for _, g := range grants {
		current, err := store.AuthorizedRoot(ctx, g.ID)
		if err != nil {
			return out, "", err
		}
		if current != g {
			return out, "", catalog.ErrConflict
		}
	}
	for _, item := range plan.Items {
		if len(issues[item.File.ID]) > 0 {
			continue
		}
		g := grants[item.File.Root]
		currentGrant, err := store.AuthorizedRoot(ctx, g.ID)
		if err != nil {
			return out, "", err
		}
		if currentGrant != g {
			return out, "", catalog.ErrConflict
		}
		actual, err := g.Source.Inspect(item.File.Path)
		if err != nil {
			return out, "", err
		}
		if !source.Matches(actual, item.File.Signature) {
			return out, "", catalog.ErrConflict
		}
		if s := item.File.Sidecar; s != nil {
			actual, err := g.Source.Inspect(s.Path)
			if err != nil {
				return out, "", err
			}
			if !source.Matches(actual, s.Signature) {
				return out, "", catalog.ErrConflict
			}
		}
	}
	revision, err := store.CatalogRevision(ctx)
	if err != nil {
		return out, "", err
	}
	if revision != snapshot.Revision {
		return out, "", catalog.ErrConflict
	}
	out.Revision = strconv.FormatInt(snapshot.Revision, 10)
	out.RequiredBytes = strconv.FormatInt(plan.RequiredBytes, 10)
	out.AvailableBytes = strconv.FormatInt(state.AvailableBytes, 10)
	out.ReadOnly = state.ReadOnly
	out.DestinationRoot = input.RootID
	approved, err := store.WriteApproved(ctx, dest)
	if err != nil {
		return out, "", err
	}
	out.CanApply = approved && !state.ReadOnly && len(out.Errors) == 0
	if a, ok := catalog.ContextAuthority(ctx); ok && !a.Principal.Allows(catalog.EditLibrary) {
		out.CanApply = false
	}
	actionable := 0
	for _, item := range out.Items {
		if len(item.Errors) > 0 {
			out.CanApply = false
		}
		if !item.AlreadyInPlace {
			actionable++
		}
	}
	if actionable == 0 && len(out.Items) > 0 {
		out.CanApply = false
		out.Warnings = append(out.Warnings, "All selected files are already at their exact destination paths; nothing to copy or move.")
	}
	stableState := state
	stableState.AvailableBytes = 0
	fingerprint, err = digest(struct {
		Snapshot     catalog.PlanningSnapshot
		Plan         organize.Plan
		Destination  source.DestinationState
		Grants       map[catalog.ID]catalog.AuthorizedRoot
		Items        []OrganizationItem
		Insufficient bool
	}{snapshot, plan, stableState, grants, out.Items, plan.RequiredBytes > state.AvailableBytes})
	return out, fingerprint, err
}

func verifyObserved(ctx context.Context, root source.Root, file catalog.ObservedFile) error {
	actual, err := root.Inspect(file.RelativePath)
	if err != nil {
		return err
	}
	if !source.Matches(actual, file.Signature) {
		return catalog.ErrConflict
	}
	check, err := (&source.Verifier{}).Verify(ctx, root, file.RelativePath, file.Signature, nil)
	if err != nil {
		return err
	}
	if check.SHA256 != file.SHA256 {
		return catalog.ErrConflict
	}
	return nil
}
