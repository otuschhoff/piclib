package drivesync

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/organize"
	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Service) Handler() jobs.Handler {
	return jobs.Handler{Kind: JobKind, Pool: "io", Timeout: 24 * time.Hour, Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, progress func(int64) error) (source.Result, error) {
		slog.Info("drive sync job started", "job", item.JobID, "plan", item.Path)
		err := s.Run(ctx, item.Path, progress)
		if err != nil {
			slog.Warn("drive sync job failed", "job", item.JobID, "plan", item.Path, "error", err)
			var provider *driveprovider.Error
			if errors.As(err, &provider) {
				retry := provider.Kind == driveprovider.Quota || provider.Kind == driveprovider.Transport || provider.Kind == driveprovider.Incomplete
				return source.Result{}, errors.Join(&source.Failure{Code: "drive_" + string(provider.Kind), Retryable: retry}, err)
			}
			return source.Result{}, err
		}
		slog.Info("drive sync job completed", "job", item.JobID, "plan", item.Path)
		return source.Result{Bytes: item.Signature.Size, SHA256: hash([]byte(item.Path))}, nil
	}}
}

func (s *Service) Apply(ctx context.Context, in ApplyRequest) (Plan, error) {
	s.admission.Lock()
	defer s.admission.Unlock()
	if err := s.owner(ctx); err != nil {
		return Plan{}, err
	}
	p, err := s.plan(ctx, in.ID)
	if err != nil {
		return Plan{}, err
	}
	if !in.Confirmed || in.Snapshot != p.Snapshot || p.State != "awaiting_review" {
		return Plan{}, ErrReview
	}
	fresh, err := s.preview(ctx, p.SelectionID, false)
	if err != nil {
		return Plan{}, err
	}
	if fresh.Snapshot != p.Snapshot {
		return Plan{}, ErrReview
	}
	choicesByKey := map[string]string{}
	for _, d := range in.Decisions {
		if choicesByKey[d.Key] != "" {
			return Plan{}, ErrReview
		}
		choicesByKey[d.Key] = d.Choice
	}
	for _, i := range p.Items {
		choice := choicesByKey[i.Key]
		if (i.Classification == "in_sync" || i.Classification == "tombstone_verified") && choice == "" {
			choice = "verify"
			in.Decisions = append(in.Decisions, Decision{i.Key, choice})
		}
		if !contains(i.Choices, choice) {
			return Plan{}, ErrReview
		}
		if (choice == "trash-remote" || choice == "recover-local") && !in.ApproveDeletes {
			return Plan{}, ErrReview
		}
		if (choice == "rename-local" || choice == "rename-remote") && !in.ApproveRenames {
			return Plan{}, ErrReview
		}
		delete(choicesByKey, i.Key)
	}
	if len(choicesByKey) != 0 {
		return Plan{}, ErrReview
	}
	prior, err := s.History(ctx)
	if err != nil {
		return Plan{}, err
	}
	for _, old := range prior {
		if old.ID == p.ID || old.SelectionID != p.SelectionID || old.Approval == nil || old.State == "verified" || old.State == "superseded" {
			continue
		}
		if old.State == "queued" || old.State == "transferring" {
			active := true
			if old.JobID != "" {
				if job, jobErr := s.cfg.Store.Job(ctx, old.JobID); jobErr == nil {
					active = job.State == "queued" || job.State == "running" || job.State == "interrupted" || job.State == "cancel_requested"
				}
			}
			if active {
				return Plan{}, catalog.ErrBusy
			}
		}
		old.State = "superseded"
		if err := s.savePlan(ctx, &old); err != nil {
			return Plan{}, err
		}
	}
	p.Approval = &in
	p.State = "queued"
	if err := s.savePlan(ctx, &p); err != nil {
		return Plan{}, err
	}
	return s.queue(ctx, p)
}
func (s *Service) queue(ctx context.Context, p Plan) (Plan, error) {
	sel, err := s.selection(ctx, p.SelectionID)
	if err != nil {
		return Plan{}, err
	}
	if err := s.permit(ctx, sel, p.Epoch); err != nil {
		return Plan{}, err
	}
	id, err := s.cfg.Store.CreateJob(ctx, catalog.Job{Key: "drive:" + p.ID + ":" + uuid.NewString(), Intent: p.Snapshot, Kind: JobKind, Pool: "io", RootID: sel.RootID, RootRevision: sel.RootRevision}, []catalog.JobItem{{Path: p.ID, Signature: source.Signature{Size: p.Bytes}}})
	if err != nil {
		return Plan{}, err
	}
	p.JobID = id
	err = s.savePlan(ctx, &p)
	return p, err
}
func (s *Service) Pause(ctx context.Context, id string) (Plan, error) {
	s.admission.Lock()
	defer s.admission.Unlock()
	if err := s.owner(ctx); err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	if cancel := s.running[id]; cancel != nil {
		cancel()
	}
	s.mu.Unlock()
	p, err := s.plan(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	p.State = "paused"
	err = s.savePlan(ctx, &p)
	if err == nil {
		err = s.cancelPlanJobs(ctx, p)
	}
	return p, err
}
func (s *Service) cancelPlanJobs(ctx context.Context, p Plan) error {
	ids := []catalog.ID{}
	if p.JobID != "" {
		ids = append(ids, p.JobID)
	}
	for _, checkpoint := range p.Progress {
		if checkpoint.OperationID == "" {
			continue
		}
		op, err := s.cfg.Store.Operation(ctx, checkpoint.OperationID)
		if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if op.Job != nil {
			ids = append(ids, *op.Job)
		}
	}
	for _, id := range ids {
		job, err := s.cfg.Store.Job(ctx, id)
		if err != nil {
			return err
		}
		if job.State == "queued" || job.State == "running" || job.State == "interrupted" {
			if err := s.cfg.Store.ControlJob(ctx, id, job.Revision, false); err != nil && !errors.Is(err, catalog.ErrConflict) {
				return err
			}
		}
	}
	return nil
}
func (s *Service) Retry(ctx context.Context, id string) (Plan, error) {
	s.admission.Lock()
	defer s.admission.Unlock()
	if err := s.owner(ctx); err != nil {
		return Plan{}, err
	}
	p, err := s.plan(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if p.Approval == nil || p.State == "verified" || p.State == "restored_requires_reconnect" || p.State == "superseded" {
		return Plan{}, ErrReview
	}
	if p.JobID != "" {
		j, err := s.cfg.Store.Job(ctx, p.JobID)
		if err != nil {
			return Plan{}, err
		}
		if j.State == "running" || j.State == "queued" {
			return Plan{}, catalog.ErrBusy
		}
	}
	p.State = "queued"
	p.Error = ""
	return s.queue(ctx, p)
}

// Run advances only persisted, explicitly approved intents. Native imports are
// queued through the existing recoverable operation engine; an awaiting_import
// plan can be retried after that operation completes, including after restart.
func (s *Service) Run(ctx context.Context, id string, progress func(int64) error) (result error) {
	defer func() { result = errors.Join(result, s.persistCurrent()) }()
	// Wait for Apply/Retry's queue() (which holds s.admission while writing p.JobID
	// after CreateJob) to finish saving the plan so Run never loads a stale revision.
	s.admission.Lock()
	s.admission.Unlock()
	p, err := s.plan(ctx, id)
	if err != nil {
		return err
	}
	if p.Approval == nil || p.State == "paused" || p.State == "restored_requires_reconnect" || p.State == "superseded" {
		return ErrReview
	}
	if p.State == "verified" {
		return nil
	}
	if retry, err := time.Parse(time.RFC3339Nano, p.RetryAt); err == nil && time.Now().Before(retry) {
		return &source.Failure{Code: "drive_backoff", Retryable: true}
	}
	defer func() { s.recordRunFailure(ctx, &p, result) }()
	authority, ok := catalog.ContextAuthority(ctx)
	if !ok || authority.Principal.ID != p.Actor.ID || authority.Principal.Revision != p.Actor.Revision {
		return catalog.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	s.mu.Lock()
	if _, exists := s.running[id]; exists || s.selectionRuns[p.SelectionID] != "" {
		s.mu.Unlock()
		return catalog.ErrBusy
	}
	if s.selectionRuns == nil {
		s.selectionRuns = map[string]string{}
	}
	if s.liveBytes == nil {
		s.liveBytes = map[string]int64{}
	}
	s.selectionRuns[p.SelectionID] = id
	s.running[id] = cancel
	s.liveBytes[id] = p.ProcessedBytes
	if s.liveActivity == nil {
		s.liveActivity = map[string]LiveActivity{}
	}
	s.liveActivity[id] = LiveActivity{Phase: "listing", Detail: "Connecting to Google Drive…"}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, id)
		delete(s.selectionRuns, p.SelectionID)
		delete(s.liveBytes, id)
		delete(s.liveActivity, id)
		s.mu.Unlock()
	}()
	release, err := s.acquireWork(ctx)
	if err != nil {
		return err
	}
	defer release()
	sel, err := s.selection(ctx, p.SelectionID)
	if err != nil {
		return err
	}
	if sel.revision != p.SelectionRevision {
		return ErrReview
	}
	provider, _, err := s.client(ctx)
	if err != nil {
		return err
	}
	libraryInfo, err := s.cfg.Store.Info(ctx)
	if err != nil {
		return err
	}
	manifestCache := map[string]*manifestNode{}
	inventoryCache := map[string]driveprovider.File{}
	var folderTree *remoteFolderTree
	permit := func() error {
		if err := s.permit(ctx, sel, p.Epoch); err != nil {
			return err
		}
		files, tree, err := walkRemoteTree(ctx, provider, sel.FolderID, inventoryCache)
		if err != nil {
			return err
		}
		if folderTree == nil {
			folderTree = tree
		}
		log, err := readManifestLog(ctx, provider, files, libraryInfo.UUID, sel.ID, manifestCache)
		if err != nil {
			return err
		}
		if log.tip == nil {
			if p.ManifestID == "" {
				return nil
			}
			return ErrReview
		}
		if log.tip.file.ID == p.ManifestID && log.tip.hash == p.ManifestHash {
			if p.Manifest == nil {
				p.Manifest = log.tip.manifest
			}
			return nil
		}
		own := p.Progress["@manifest"]
		if own.RemoteID != "" && log.tip.file.ID == own.RemoteID && log.tip.hash == own.ExpectedHash && log.tip.manifest.ParentID == p.ManifestID && log.tip.manifest.ParentHash == p.ManifestHash && log.tip.file.AppProperties[driveprovider.OperationKey] == own.Intent {
			if p.Manifest == nil && p.ManifestID != "" {
				if parent := manifestCache[p.ManifestID]; parent != nil && parent.hash == p.ManifestHash {
					p.Manifest = parent.manifest
				}
			}
			return nil
		}
		return ErrReview
	}
	if err := permit(); err != nil {
		return err
	}
	p.State = "transferring"
	if err := s.savePlan(ctx, &p); err != nil {
		return err
	}
	decisions := map[string]string{}
	for _, d := range p.Approval.Decisions {
		decisions[d.Key] = d.Choice
	}
	transferFilesTotal := 0
	transferFilesDone := 0
	for _, item := range p.Items {
		ch := decisions[item.Key]
		if ch == "skip" || ch == "verify" || ch == "" {
			continue
		}
		transferFilesTotal++
		if p.Progress[item.Key].State == "verified" {
			transferFilesDone++
		}
	}
	totalSteps := 3
	if sel.BackupCatalog {
		totalSteps = 4
	}
	s.setLiveActivity(id, LiveActivity{
		Phase:      "uploading",
		Detail:     fmt.Sprintf("Step 1/%d: Syncing %d file(s) with Google Drive…", totalSteps, transferFilesTotal),
		FilesDone:  transferFilesDone,
		FilesTotal: transferFilesTotal,
	})
	next := map[string]Baseline{}
	for k, b := range sel.Baseline {
		next[k] = b
	}
	manifestItems := map[string]ManifestItem{}
	if p.Manifest != nil {
		for _, i := range p.Manifest.Items {
			manifestItems[i.Key] = i
		}
	}
	// Parallelize pure new local->Drive uploads across the configured worker pool
	// to maximize throughput on large libraries while throttling SQLite plan saves.
	acct, _, _ := s.loadAccount(ctx)
	workers := effectiveUploadWorkers(acct.UploadWorkers)
	if workers > 1 {
		var parallelItems []Item
		for _, item := range p.Items {
			if decisions[item.Key] == "keep-local" && item.Local != nil && item.Remote == nil && p.Progress[item.Key].State != "verified" {
				parallelItems = append(parallelItems, item)
			}
		}
		if len(parallelItems) > 1 {
			if err := s.runParallelUploads(ctx, &p, sel, parallelItems, workers, provider, folderTree, next, manifestItems, progress); err != nil {
				return err
			}
		}
		if p.Approval.ApproveRenames {
			var renameItems []Item
			for _, item := range p.Items {
				if decisions[item.Key] == "rename-remote" && item.Local != nil && item.Remote != nil && item.Baseline != nil && p.Progress[item.Key].State != "verified" {
					renameItems = append(renameItems, item)
				}
			}
			if len(renameItems) > 1 {
				if err := s.runParallelRenames(ctx, &p, sel, renameItems, min(workers, 4), provider, next, manifestItems, progress); err != nil {
					return err
				}
			}
		}
		if p.Approval.ApproveDeletes {
			var trashItems []Item
			for _, item := range p.Items {
				if decisions[item.Key] == "trash-remote" && item.Remote != nil && item.Baseline != nil && p.Progress[item.Key].State != "verified" {
					trashItems = append(trashItems, item)
				}
			}
			if len(trashItems) > 1 {
				if err := s.runParallelTrashes(ctx, &p, sel, trashItems, min(workers, 4), provider, next, manifestItems, progress); err != nil {
					return err
				}
			}
		}
	}
	var metaOnlyItems []Item
	for _, item := range p.Items {
		if decisions[item.Key] == "keep-local" && item.Local != nil && item.Remote != nil && item.LocalHash == item.RemoteHash && item.Local.Private == isObfuscatedName(item.Remote.Name) && p.Progress[item.Key].State != "verified" {
			metaOnlyItems = append(metaOnlyItems, item)
		}
	}
	if len(metaOnlyItems) > 1 {
		if err := s.runParallelMetadataUpdates(ctx, &p, sel, metaOnlyItems, max(1, min(workers, 6)), provider, folderTree, next, manifestItems, progress); err != nil {
			return err
		}
	}
	for _, item := range p.Items {
		checkpoint := p.Progress[item.Key]
		if checkpoint.State == "verified" {
			if checkpoint.Result != nil {
				next[item.Key] = *checkpoint.Result
				m := itemMetadata(item, decisions[item.Key])
				if checkpoint.Metadata != nil {
					m = *checkpoint.Metadata
				}
				manifestItems[item.Key] = manifestEntry(*checkpoint.Result, m)
			}
			if checkpoint.Extra != nil {
				next[checkpoint.Extra.Key] = *checkpoint.Extra
				m := valueMetadata(item.Metadata)
				if checkpoint.ExtraMetadata != nil {
					m = *checkpoint.ExtraMetadata
				}
				manifestItems[checkpoint.Extra.Key] = manifestEntry(*checkpoint.Extra, m)
			}
			continue
		}
		choice := decisions[item.Key]
		if choice == "skip" {
			continue
		}
		if choice == "verify" {
			var baseline Baseline
			if item.Baseline != nil && item.Baseline.Tombstone && item.Local == nil && item.Remote == nil {
				baseline = *item.Baseline
			} else {
				if item.Local == nil || item.Remote == nil {
					return ErrReview
				}
				baseline = baselineFor(item, *item.Local, item.Remote.ID, item.LocalHash, item.LocalMetadataHash, item.Remote.Name)
			}
			m := itemMetadata(item, choice)
			next[baseline.Key] = baseline
			manifestItems[baseline.Key] = manifestEntry(baseline, m)
			continue
		}
		if err := permit(); err != nil {
			return err
		}
		if checkpoint.Intent == "" {
			checkpoint.Intent = uuid.NewString()
			p.Progress[item.Key] = checkpoint
			if err := s.savePlan(ctx, &p); err != nil {
				return err
			}
		}
		if err := s.recheckItem(ctx, sel, item, checkpoint, provider, folderTree); err != nil {
			return err
		}
		var baseline Baseline
		switch choice {
		case "keep-local":
			if item.Local == nil {
				return ErrReview
			}
			if item.Remote != nil && item.LocalHash == item.RemoteHash && item.Local.Private == isObfuscatedName(item.Remote.Name) {
				baseline = baselineFor(item, *item.Local, item.Remote.ID, item.LocalHash, item.LocalMetadataHash, item.Remote.Name)
				if err := s.recheckLocal(ctx, sel, *item.Local); err != nil {
					return err
				}
				break
			}
			f, err := s.upload(ctx, &p, sel, item, item.Local, provider, folderTree, false, permit)
			if err != nil {
				return err
			}
			baseline = baselineFor(item, *item.Local, f.ID, item.LocalHash, item.LocalMetadataHash, f.Name)
			if err := s.recheckLocal(ctx, sel, *item.Local); err != nil {
				return err
			}
		case "keep-remote":
			if item.Local != nil && item.LocalHash == item.RemoteHash {
				if err := s.mergeMetadata(ctx, sel, item.Local.ID, item.Metadata, func() error {
					current, err := s.metadata(ctx, sel, *item.Local)
					if err != nil {
						return err
					}
					if digest(current) != item.LocalMetadataHash {
						return ErrReview
					}
					return nil
				}); err != nil {
					return err
				}
				m, err := s.metadata(ctx, sel, *item.Local)
				if err != nil {
					return err
				}
				baseline = baselineFor(item, *item.Local, item.Remote.ID, item.RemoteHash, digest(m), item.Remote.Name)
				checkpoint = p.Progress[item.Key]
				checkpoint.Metadata = &m
				p.Progress[item.Key] = checkpoint
				break
			}
			b, waiting, err := s.download(ctx, &p, sel, item, provider, false, permit)
			if err != nil {
				return err
			}
			if waiting {
				p.State = "awaiting_import"
				return s.savePlan(ctx, &p)
			}
			baseline = b
		case "keep-both":
			if item.Local != nil && item.Remote != nil {
				f, err := s.upload(ctx, &p, sel, item, item.Local, provider, folderTree, true, permit)
				if err != nil {
					return err
				}
				baseline = baselineFor(item, *item.Local, f.ID, item.LocalHash, item.LocalMetadataHash, f.Name)
				b, waiting, err := s.download(ctx, &p, sel, item, provider, true, permit)
				if err != nil {
					return err
				}
				if waiting {
					p.State = "awaiting_import"
					return s.savePlan(ctx, &p)
				}
				b.Key = "remote:" + item.Remote.ID
				checkpoint = p.Progress[item.Key]
				checkpoint.Extra = &b
				checkpoint.ExtraMetadata = checkpoint.Metadata
				checkpoint.Metadata = item.LocalMetadata
				p.Progress[item.Key] = checkpoint
				next[b.Key] = b
				m := valueMetadata(item.Metadata)
				if checkpoint.ExtraMetadata != nil {
					m = *checkpoint.ExtraMetadata
				}
				manifestItems[b.Key] = manifestEntry(b, m)
			} else if item.Local != nil {
				f, err := s.upload(ctx, &p, sel, item, item.Local, provider, folderTree, true, permit)
				if err != nil {
					return err
				}
				baseline = baselineFor(item, *item.Local, f.ID, item.LocalHash, item.LocalMetadataHash, f.Name)
			} else {
				b, waiting, err := s.download(ctx, &p, sel, item, provider, true, permit)
				if err != nil {
					return err
				}
				if waiting {
					p.State = "awaiting_import"
					return s.savePlan(ctx, &p)
				}
				baseline = b
			}
		case "trash-remote":
			if item.Baseline == nil || item.Remote == nil || !p.Approval.ApproveDeletes {
				return ErrReview
			}
			current, err := provider.Get(ctx, item.Remote.ID)
			if err != nil {
				return err
			}
			var f driveprovider.File
			if current.Trashed && current.AppProperties[driveprovider.OperationKey] == checkpoint.Intent {
				f = current
			} else {
				etag := item.Remote.ETag
				if etag == "" {
					if !sameListedRemote(*item.Remote, current) {
						return ErrReview
					}
					etag = current.ETag
				}
				f, err = provider.Trash(ctx, item.Remote.ID, etag, checkpoint.Intent)
			}
			if err != nil {
				return err
			}
			if !f.Trashed {
				return ErrReview
			}
			if item.Classification == "remote_duplicate" {
				delete(next, item.Key)
				delete(manifestItems, item.Key)
				checkpoint = p.Progress[item.Key]
				checkpoint.State = "verified"
				checkpoint.Bytes = item.Bytes
				checkpoint.Result = nil
				p.Progress[item.Key] = checkpoint
				p.ProcessedBytes += item.Bytes
				if err := s.savePlan(ctx, &p); err != nil {
					return err
				}
				continue
			}
			baseline = *item.Baseline
			baseline.Tombstone = true
		case "recover-local", "rename-local":
			if item.Local == nil || item.Baseline == nil {
				return ErrReview
			}
			dest := path.Join(sel.Subpath, ".piclib-recovery", "drive", p.ID, path.Base(item.Path))
			if choice == "rename-local" {
				if item.Remote == nil {
					return ErrReview
				}
				dest = path.Join(path.Dir(item.Path), item.Remote.Name)
				if !within(sel.Subpath, dest) {
					return ErrReview
				}
			}
			checkpoint.State = "moving"
			p.Progress[item.Key] = checkpoint
			if err := s.savePlan(ctx, &p); err != nil {
				return err
			}
			sig, err := s.moveLocal(ctx, sel, item, dest, choice == "recover-local", permit)
			if err != nil {
				return err
			}
			_ = sig
			baseline = *item.Baseline
			if choice == "recover-local" {
				baseline.Tombstone = true
			} else {
				baseline.RemoteName = item.Remote.Name
			}
			if choice == "rename-local" {
				baseline.Path = dest
			}
		case "rename-remote":
			if item.Local == nil || item.Remote == nil || item.Baseline == nil || !p.Approval.ApproveRenames {
				return ErrReview
			}
			current, err := provider.Get(ctx, item.Remote.ID)
			if err != nil {
				return err
			}
			var f driveprovider.File
			if current.Name == path.Base(item.Path) && current.AppProperties[driveprovider.OperationKey] == checkpoint.Intent {
				f = current
			} else {
				etag := item.Remote.ETag
				if etag == "" {
					if !sameListedRemote(*item.Remote, current) {
						return ErrReview
					}
					etag = current.ETag
				}
				f, err = provider.Rename(ctx, item.Remote.ID, etag, path.Base(item.Path), checkpoint.Intent)
			}
			if err != nil {
				return err
			}
			if f.Name != path.Base(item.Path) {
				return ErrReview
			}
			baseline = baselineFor(item, *item.Local, f.ID, item.LocalHash, item.LocalMetadataHash, f.Name)
		default:
			return ErrReview
		}
		if err := permit(); err != nil {
			return err
		}
		for _, item := range p.Items {
			if decisions[item.Key] == "keep-remote" && item.Local != nil {
				check := p.Progress[item.Key]
				if check.Result != nil && check.Result.File != item.Local.ID && !strings.HasSuffix(item.Key, ":sidecar") {
					found := false
					for _, id := range sel.Superseded {
						if id == item.Local.ID {
							found = true
						}
					}
					if !found {
						sel.Superseded = append(sel.Superseded, item.Local.ID)
					}
				}
			}
		}
		checkpoint = p.Progress[item.Key]
		checkpoint.State = "verified"
		checkpoint.Bytes = item.Bytes
		checkpoint.Result = &baseline
		p.Progress[item.Key] = checkpoint
		next[item.Key] = baseline
		m := itemMetadata(item, choice)
		if baseline.Tombstone && baseline.Metadata != nil {
			m = *baseline.Metadata
		}
		if checkpoint.Metadata != nil {
			m = *checkpoint.Metadata
		}
		baseline.Metadata = &m
		checkpoint.Result = &baseline
		p.Progress[item.Key] = checkpoint
		next[item.Key] = baseline
		manifestItems[item.Key] = manifestEntry(baseline, m)
		p.ProcessedBytes += item.Bytes
		s.mu.Lock()
		if s.liveBytes != nil {
			s.liveBytes[p.ID] = p.ProcessedBytes
		}
		if s.liveActivity != nil {
			act := s.liveActivity[p.ID]
			act.Phase = "uploading"
			act.FilesDone++
			act.CurrentFile = item.Path
			act.Detail = fmt.Sprintf("Synced %d / %d files", act.FilesDone, act.FilesTotal)
			s.liveActivity[p.ID] = act
		}
		s.mu.Unlock()
		if err := s.savePlan(ctx, &p); err != nil {
			return err
		}
		if progress != nil {
			if err := progress(p.ProcessedBytes); err != nil {
				return err
			}
		}
	}
	// A later representation can change the preferred representation/edition
	// of an earlier, verified item. Carry only those approved related changes.
	for key, checkpoint := range p.Progress {
		if checkpoint.State == "verified" && checkpoint.Result != nil {
			next[key] = *checkpoint.Result
			meta := valueMetadata(checkpoint.Result.Metadata)
			if checkpoint.Metadata != nil {
				meta = *checkpoint.Metadata
			}
			manifestItems[key] = manifestEntry(*checkpoint.Result, meta)
		}
		if checkpoint.Extra != nil {
			next[checkpoint.Extra.Key] = *checkpoint.Extra
			meta := valueMetadata(checkpoint.Extra.Metadata)
			if checkpoint.ExtraMetadata != nil {
				meta = *checkpoint.ExtraMetadata
			}
			manifestItems[checkpoint.Extra.Key] = manifestEntry(*checkpoint.Extra, meta)
		}
	}
	// Complete pagination and revalidate each object immediately before making
	// the manifest generation visible. No complete baseline follows a partial run.
	s.setLiveActivity(id, LiveActivity{
		Phase:  "verifying",
		Detail: fmt.Sprintf("Step 2/%d: Listing Google Drive folder to verify synced files…", totalSteps),
	})
	if err := permit(); err != nil {
		return err
	}
	files, verifiedTree, err := walkRemoteTree(ctx, provider, sel.FolderID, inventoryCache)
	if err != nil {
		return err
	}
	folderTree = verifiedTree
	byID := map[string]driveprovider.File{}
	for _, f := range files {
		byID[f.ID] = f
	}
	localFiles, err := s.cfg.Store.DriveFiles(ctx, sel.RootID, sel.Subpath)
	if err != nil {
		return err
	}
	localByID := map[catalog.ID]catalog.PlanningFile{}
	for _, f := range localFiles {
		localByID[f.ID] = f
	}
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return err
	}
	identities, err := s.cfg.Store.DriveMetadataIdentities(ctx, sel.ID)
	if err != nil {
		return err
	}
	verifyTotal := 0
	for _, i := range manifestItems {
		if !i.Tombstone {
			verifyTotal++
		}
	}
	verifyDone := 0
	lastVerifyReport := time.Now()
	s.setLiveActivity(id, LiveActivity{
		Phase:      "verifying",
		Detail:     fmt.Sprintf("Step 2/%d: Verifying 0 / %d synced files…", totalSteps, verifyTotal),
		FilesDone:  0,
		FilesTotal: verifyTotal,
	})
	for key, i := range manifestItems {
		if i.Tombstone {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		f, ok := byID[i.RemoteID]
		if !ok {
			return fmt.Errorf("publish-payload-missing: %w", ErrReview)
		}
		checkpoint := p.Progress[key]
		expectedWireBytes := i.Bytes
		if isObfuscatedName(next[key].RemoteName) {
			expectedWireBytes += obfuscatedHeaderBytes
		}
		if checkpoint.RemoteID == i.RemoteID && checkpoint.Intent != "" && checkpoint.ExpectedHash == i.SHA256 {
			parentFolder := sel.FolderID
			if targetID, ok := folderTree.idFor(relativeSubdir(sel.Subpath, i.Path)); ok {
				parentFolder = targetID
			}
			expectedWireHash := i.SHA256
			if checkpoint.WireHash != "" {
				expectedWireHash = checkpoint.WireHash
			}
			if !listedUploadMatches(f, f.ID, checkpoint.Intent, parentFolder, next[key].RemoteName, expectedWireBytes, expectedWireHash) {
				_, err := verifyOwnUpload(ctx, provider, f.ID, checkpoint.Intent, parentFolder, catalog.PlanningFile{Path: next[key].RemoteName, SHA256: i.SHA256}, expectedWireBytes, func() error { return s.permit(ctx, sel, p.Epoch) }, checkpoint.WireHash)
				if err != nil {
					return err
				}
			}
		} else if !isObfuscatedName(f.Name) && f.SHA256Checksum != "" && strings.EqualFold(f.SHA256Checksum, i.SHA256) && f.Size == expectedWireBytes && f.Name == next[key].RemoteName {
			// Drive v3 List already returned the immutable SHA-256 and exact
			// size for this non-obfuscated object; avoid re-downloading the
			// entire library before publishing the manifest.
		} else {
			data, verified, err := downloadRemote(ctx, provider, f, MaxFileBytes)
			if err != nil {
				return err
			}
			plain, isObf, deobfErr := deobfuscateBytes(data)
			if deobfErr != nil || (isObfuscatedName(f.Name) && !isObf) || hash(plain) != i.SHA256 || !sameListedRemote(f, verified) {
				return fmt.Errorf("publish-payload-readback: %w", ErrReview)
			}
		}
		if b, ok := next[key]; ok && !b.Tombstone {
			sig, err := root.Source.Inspect(b.Path)
			if err != nil {
				return err
			}
			local, hasLocal := localByID[b.File]
			if !strings.HasSuffix(key, ":sidecar") && !hasLocal {
				return fmt.Errorf("publish-native-instance: %w", ErrReview)
			}
			// Reuse the verified catalog SHA-256 when the live file signature
			// still matches the catalog observation; re-hash if anything moved.
			if hasLocal && len(local.SHA256) == 64 && source.Matches(sig, local.Signature) {
				if local.SHA256 != b.Hash {
					return ErrReview
				}
			} else {
				check, err := (&source.Verifier{}).Verify(ctx, root.Source, b.Path, sig, nil)
				if err != nil || check.SHA256 != b.Hash {
					return errors.Join(ErrReview, err)
				}
			}
			if !strings.HasSuffix(key, ":sidecar") {
				m, err := s.metadataWithIdentities(ctx, sel, local, identities)
				if err != nil {
					return err
				}
				if digest(m) != b.MetadataHash {
					return fmt.Errorf("publish-native-metadata: %w", ErrReview)
				}
			}
		}
		verifyDone++
		if verifyDone == verifyTotal || verifyDone%100 == 0 || time.Since(lastVerifyReport) >= 250*time.Millisecond {
			lastVerifyReport = time.Now()
			s.setLiveActivity(id, LiveActivity{
				Phase:      "verifying",
				Detail:     fmt.Sprintf("Step 2/%d: Verifying %d / %d synced files…", totalSteps, verifyDone, verifyTotal),
				FilesDone:  verifyDone,
				FilesTotal: verifyTotal,
			})
		}
	}
	info, err := s.cfg.Store.Info(ctx)
	if err != nil {
		return err
	}
	generation := int64(1)
	if p.Manifest != nil {
		generation = p.Manifest.Generation + 1
	}
	m := Manifest{Version: 2, Namespace: info.UUID, SelectionID: sel.ID, Generation: generation, ParentID: p.ManifestID, ParentHash: p.ManifestHash, Items: []ManifestItem{}}
	for _, i := range manifestItems {
		m.Items = append(m.Items, i)
	}
	sort.Slice(m.Items, func(i, j int) bool { return m.Items[i].Key < m.Items[j].Key })
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(data) > MaxManifestBytes {
		return ErrUnsupported
	}
	s.setLiveActivity(id, LiveActivity{
		Phase:  "publishing",
		Detail: fmt.Sprintf("Step 3/%d: Uploading sync manifest (%d KiB) to Google Drive…", totalSteps, max(1, (len(data)+1023)/1024)),
	})
	manifestLocal := catalog.PlanningFile{Path: manifestName(m.Generation, p.ID), SHA256: hash(data), Signature: source.Signature{Size: int64(len(data))}}
	f, err := s.uploadBytes(ctx, &p, sel, "@manifest", manifestLocal, data, "", "", provider, permit)
	if err != nil {
		return err
	}
	if err := s.point("manifest_published"); err != nil {
		return err
	}
	s.setLiveActivity(id, LiveActivity{
		Phase:  "publishing",
		Detail: fmt.Sprintf("Step 3/%d: Confirming manifest & saving local sync checkpoint…", totalSteps),
	})
	if err := permit(); err != nil {
		return err
	}
	sel.Baseline = next
	sel.ManifestID = f.ID
	sel.ManifestETag = f.ETag
	sel.Generation = m.Generation
	sel.VerifiedAt = time.Now().UTC().Format(time.RFC3339Nano)
	sel.State = "verified"
	p.State = "verified"
	p.VerifiedAt = sel.VerifiedAt
	p.Error = ""
	if err := s.commitVerified(ctx, &sel, &p); err != nil {
		return err
	}
	if sel.BackupCatalog {
		s.setLiveActivity(id, LiveActivity{
			Phase:  "backup",
			Detail: "Step 4/4: Backing up catalog SQLite database to Google Drive…",
		})
		if err := s.uploadCatalogBackup(ctx, &sel, provider); err != nil {
			slog.Warn("drive catalog backup failed after verified photo sync", "selection", sel.ID, "error", err)
		}
	}
	return nil
}
func valueMetadata(m *Metadata) Metadata {
	if m == nil {
		return Metadata{}
	}
	return *m
}
func itemMetadata(i Item, choice string) Metadata {
	if choice == "keep-remote" {
		return valueMetadata(i.Metadata)
	}
	return valueMetadata(i.LocalMetadata)
}
func manifestEntry(b Baseline, m Metadata) ManifestItem {
	return ManifestItem{Key: b.Key, Path: b.Path, RemoteID: b.RemoteID, SHA256: b.Hash, Bytes: b.Bytes, Metadata: m, Tombstone: b.Tombstone}
}
func baselineFor(i Item, f catalog.PlanningFile, id, hash, meta, name string) Baseline {
	return Baseline{Key: i.Key, Path: f.Path, RemoteID: id, Hash: hash, MetadataHash: meta, RemoteName: name, File: f.ID, Photo: f.Photo, Version: f.Version, Bytes: f.Signature.Size}
}

func (s *Service) recheckLocal(ctx context.Context, sel Selection, f catalog.PlanningFile) error {
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return err
	}
	if !within(sel.Subpath, f.Path) {
		return ErrReview
	}
	sig, err := root.Source.Inspect(f.Path)
	if err != nil {
		return err
	}
	if !source.Matches(sig, f.Signature) {
		return ErrReview
	}
	check, err := (&source.Verifier{}).Verify(ctx, root.Source, f.Path, sig, nil)
	if err != nil {
		return err
	}
	if check.SHA256 != f.SHA256 {
		return ErrReview
	}
	m, err := s.metadata(ctx, sel, f)
	if err != nil {
		return err
	}
	_ = m
	return nil
}
func (s *Service) recheckItem(ctx context.Context, sel Selection, i Item, checkpoint Progress, p Provider, folderTree *remoteFolderTree) error {
	if checkpoint.OperationID != "" || checkpoint.State == "uploaded" || checkpoint.State == "moving" {
		return nil
	}
	if i.Local != nil {
		if err := s.recheckLocal(ctx, sel, *i.Local); err != nil {
			return err
		}
		m, err := s.metadata(ctx, sel, *i.Local)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(i.Key, ":sidecar") && digest(m) != i.LocalMetadataHash {
			return ErrReview
		}
	}
	if i.Remote != nil {
		f, err := p.Get(ctx, i.Remote.ID)
		if err != nil {
			return err
		}
		inTree := len(f.Parents) == 1 && (f.Parents[0] == sel.FolderID || (folderTree != nil && folderTree.hasID(f.Parents[0])))
		if (!sameListedRemote(*i.Remote, f) || f.Trashed) && f.AppProperties[driveprovider.OperationKey] != checkpoint.Intent || !inTree {
			return ErrReview
		}
	}
	return nil
}

func (s *Service) upload(ctx context.Context, p *Plan, sel Selection, i Item, f *catalog.PlanningFile, provider Provider, folderTree *remoteFolderTree, newObject bool, permit func() error) (driveprovider.File, error) {
	if err := s.recheckLocal(ctx, sel, *f); err != nil {
		return driveprovider.File{}, err
	}
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return driveprovider.File{}, err
	}
	var data []byte
	if f.Signature.Size < 1 || f.Signature.Size > MaxFileBytes {
		return driveprovider.File{}, ErrUnsupported
	}
	err = (&source.Verifier{}).WithFile(ctx, root.Source, f.Path, f.Signature, func(file *os.File) error {
		data = make([]byte, f.Signature.Size)
		_, err := io.ReadFull(file, data)
		if err != nil {
			return err
		}
		var extra [1]byte
		if n, err := file.Read(extra[:]); n != 0 || err != io.EOF {
			return ErrReview
		}
		return nil
	})
	if err != nil {
		return driveprovider.File{}, err
	}
	if int64(len(data)) > MaxFileBytes || hash(data) != f.SHA256 {
		return driveprovider.File{}, ErrReview
	}
	// Replacements are new stable-ID immutable blobs, never an unsafe overwrite.
	// The reviewed original must still match after staging and before linking.
	wireData := data
	wireFile := *f
	if f.Private {
		wireData, err = obfuscateBytes(data)
		if err != nil {
			return driveprovider.File{}, err
		}
		wireFile.Path = obfuscatedPayloadName(i.Key)
	}
	wireHash := hash(wireData)
	cp := p.Progress[i.Key]
	cp.WireHash = wireHash
	p.Progress[i.Key] = cp
	targetFolder := sel.FolderID
	if folderTree != nil {
		var dirErr error
		targetFolder, dirErr = folderTree.ensureDir(ctx, provider, relativeSubdir(sel.Subpath, f.Path))
		if dirErr != nil {
			return driveprovider.File{}, dirErr
		}
	}
	result, err := s.uploadBytesInFolder(ctx, p, sel, i.Key, targetFolder, wireFile, wireData, "", "", provider, permit)
	if err != nil {
		return result, err
	}
	if i.Remote != nil && !newObject {
		current, err := provider.Get(ctx, i.Remote.ID)
		if err != nil {
			return result, err
		}
		if !sameListedRemote(*i.Remote, current) {
			return result, ErrReview
		}
	}
	return result, nil
}

func (s *Service) uploadBytes(ctx context.Context, p *Plan, sel Selection, key string, f catalog.PlanningFile, data []byte, id, etag string, provider Provider, permit func() error) (driveprovider.File, error) {
	return s.uploadBytesInFolder(ctx, p, sel, key, sel.FolderID, f, data, id, etag, provider, permit)
}

func (s *Service) uploadBytesInFolder(ctx context.Context, p *Plan, sel Selection, key, targetFolder string, f catalog.PlanningFile, data []byte, id, etag string, provider Provider, permit func() error) (driveprovider.File, error) {
	ownPermit := func() error { return s.permit(ctx, sel, p.Epoch) }
	checkpoint := p.Progress[key]
	if checkpoint.Intent == "" {
		checkpoint.Intent = uuid.NewString()
	}
	if checkpoint.ExpectedHash != "" && checkpoint.ExpectedHash != f.SHA256 {
		return driveprovider.File{}, ErrReview
	}
	checkpoint.ExpectedHash = f.SHA256
	if checkpoint.RemoteID == "" {
		if id == "" {
			var err error
			id, err = provider.GenerateID(ctx)
			if err != nil {
				return driveprovider.File{}, err
			}
		}
		checkpoint.RemoteID = id
		p.Progress[key] = checkpoint
		if err := s.savePlan(ctx, p); err != nil {
			return driveprovider.File{}, err
		}
	}
	id = checkpoint.RemoteID
	existing, err := provider.Get(ctx, id)
	if err == nil {
		if existing.AppProperties[driveprovider.OperationKey] == checkpoint.Intent {
			verified, err := verifyOwnUpload(ctx, provider, id, checkpoint.Intent, targetFolder, f, int64(len(data)), ownPermit, checkpoint.WireHash)
			if err != nil {
				return driveprovider.File{}, err
			}
			if err := permit(); err != nil {
				return driveprovider.File{}, err
			}
			checkpoint.State = "uploaded"
			p.Progress[key] = checkpoint
			if err := s.savePlan(ctx, p); err != nil {
				return driveprovider.File{}, err
			}
			return verified, nil
		}
		if etag == "" || existing.ETag != etag {
			return driveprovider.File{}, ErrReview
		}
	} else {
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.NotFound {
			return driveprovider.File{}, err
		}
		if etag != "" {
			return driveprovider.File{}, ErrReview
		}
	}
	if err := permit(); err != nil {
		return driveprovider.File{}, err
	}
	session, err := s.readCapability(p.ID, key)
	if err != nil {
		return driveprovider.File{}, err
	}
	req := driveprovider.UploadRequest{ID: id, ParentID: targetFolder, Name: path.Base(f.Path), MIMEType: uploadMIME(f.Path), Intent: checkpoint.Intent, ETag: etag, Content: data, Update: etag != "", SessionURL: session, BeforeChunk: func() error {
		return s.permit(ctx, sel, p.Epoch)
	}, PersistSession: func(value string) error {
		if err := s.permit(ctx, sel, p.Epoch); err != nil {
			return err
		}
		// Disconnect cancels the run and deletes capabilities under this same
		// mutex, so a late resumable-init response cannot recreate a secret.
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.writeCapability(p.ID, key, value)
	}}
	result, err := provider.Upload(ctx, req)
	if err != nil {
		return result, err
	}
	if err := ownPermit(); err != nil {
		return result, err
	}
	verified, err := verifyOwnUpload(ctx, provider, id, checkpoint.Intent, targetFolder, f, int64(len(data)), ownPermit, checkpoint.WireHash)
	if err != nil {
		return result, err
	}
	if result.ID != id {
		return result, ErrReview
	}
	result = verified
	if err := permit(); err != nil {
		return result, err
	}
	checkpoint.State = "uploaded"
	p.Progress[key] = checkpoint
	if err := s.savePlan(ctx, p); err != nil {
		return result, err
	}
	_ = s.writeCapability(p.ID, key, "")
	return result, nil
}

func (s *Service) runParallelUploads(
	ctx context.Context,
	p *Plan,
	sel Selection,
	items []Item,
	workers int,
	provider Provider,
	folderTree *remoteFolderTree,
	next map[string]Baseline,
	manifestItems map[string]ManifestItem,
	progress func(int64) error,
) error {
	if workers > len(items) {
		workers = len(items)
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var permitMu sync.Mutex
	var lastPermit time.Time
	fastPermit := func() error {
		if err := workCtx.Err(); err != nil {
			return err
		}
		permitMu.Lock()
		recent := !lastPermit.IsZero() && time.Since(lastPermit) < 2*time.Second
		permitMu.Unlock()
		if recent {
			return nil
		}
		if err := s.permit(workCtx, sel, p.Epoch); err != nil {
			return err
		}
		permitMu.Lock()
		lastPermit = time.Now()
		permitMu.Unlock()
		return nil
	}
	root, err := s.cfg.Store.AuthorizedRoot(workCtx, sel.RootID)
	if err != nil {
		return err
	}
	jobsCh := make(chan Item)
	var planMu sync.Mutex
	var firstErr error
	var errOnce sync.Once
	recordErr := func(e error) {
		if e == nil {
			return
		}
		errOnce.Do(func() {
			firstErr = e
			cancel()
		})
	}
	lastSave := time.Now()
	lastProgress := time.Now()
	unsaved := 0
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobsCh {
				if workCtx.Err() != nil {
					return
				}
				if err := fastPermit(); err != nil {
					recordErr(err)
					return
				}
				f := *item.Local
				planMu.Lock()
				checkpoint := p.Progress[item.Key]
				planMu.Unlock()
				if checkpoint.Intent == "" {
					checkpoint.Intent = uuid.NewString()
				}
				if !within(sel.Subpath, f.Path) {
					recordErr(ErrReview)
					return
				}
				sig, inspectErr := root.Source.Inspect(f.Path)
				if inspectErr != nil {
					recordErr(inspectErr)
					return
				}
				if !source.Matches(sig, f.Signature) {
					recordErr(ErrReview)
					return
				}
				if f.Signature.Size < 1 || f.Signature.Size > MaxFileBytes {
					recordErr(ErrUnsupported)
					return
				}
				var data []byte
				readErr := (&source.Verifier{}).WithFile(workCtx, root.Source, f.Path, f.Signature, func(file *os.File) error {
					data = make([]byte, f.Signature.Size)
					if _, err := io.ReadFull(file, data); err != nil {
						return err
					}
					var extra [1]byte
					if n, err := file.Read(extra[:]); n != 0 || err != io.EOF {
						return ErrReview
					}
					return nil
				})
				if readErr != nil {
					recordErr(readErr)
					return
				}
				if int64(len(data)) > MaxFileBytes || hash(data) != f.SHA256 {
					recordErr(ErrReview)
					return
				}
				wireData := data
				wireFile := f
				if f.Private {
					var obfErr error
					wireData, obfErr = obfuscateBytes(data)
					if obfErr != nil {
						recordErr(obfErr)
						return
					}
					wireFile.Path = obfuscatedPayloadName(item.Key)
				}
				wireHash := hash(wireData)
				targetFolder := sel.FolderID
				if folderTree != nil {
					var dirErr error
					targetFolder, dirErr = folderTree.ensureDir(workCtx, provider, relativeSubdir(sel.Subpath, f.Path))
					if dirErr != nil {
						recordErr(dirErr)
						return
					}
				}
				var verified driveprovider.File
				var uploadErr error
				for attempt := range 4 {
					if attempt > 0 {
						backoff := time.Duration(attempt) * time.Second
						select {
						case <-workCtx.Done():
							return
						case <-time.After(backoff):
						}
					}
					id := checkpoint.RemoteID
					if id == "" || attempt > 0 {
						var genErr error
						id, genErr = provider.GenerateID(workCtx)
						if genErr != nil {
							uploadErr = genErr
							continue
						}
						checkpoint.Intent = uuid.NewString()
					}
					req := driveprovider.UploadRequest{
						ID:          id,
						ParentID:    targetFolder,
						Name:        path.Base(wireFile.Path),
						MIMEType:    uploadMIME(wireFile.Path),
						Intent:      checkpoint.Intent,
						Content:     wireData,
						BeforeChunk: fastPermit,
					}
					result, upErr := provider.Upload(workCtx, req)
					if upErr != nil {
						uploadErr = upErr
						var pe *driveprovider.Error
						if errors.As(upErr, &pe) && (pe.Kind == driveprovider.Conflict || pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					if result.ID != id {
						uploadErr = ErrReview
						break
					}
					if listedUploadMatches(result, id, checkpoint.Intent, targetFolder, wireFile.Path, int64(len(wireData)), wireHash) {
						verified = result
						uploadErr = nil
						break
					}
					v, verErr := verifyOwnUpload(workCtx, provider, id, checkpoint.Intent, targetFolder, wireFile, int64(len(wireData)), fastPermit, wireHash)
					if verErr != nil {
						uploadErr = verErr
						var pe *driveprovider.Error
						if errors.As(verErr, &pe) && (pe.Kind == driveprovider.Conflict || pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					verified = v
					uploadErr = nil
					break
				}
				if uploadErr != nil {
					recordErr(uploadErr)
					return
				}
				baseline := baselineFor(item, f, verified.ID, item.LocalHash, item.LocalMetadataHash, verified.Name)
				m := itemMetadata(item, "keep-local")
				baseline.Metadata = &m
				checkpoint.RemoteID = verified.ID
				checkpoint.ExpectedHash = f.SHA256
				checkpoint.WireHash = wireHash
				checkpoint.State = "verified"
				checkpoint.Bytes = item.Bytes
				checkpoint.Result = &baseline
				checkpoint.Metadata = &m

				planMu.Lock()
				p.Progress[item.Key] = checkpoint
				next[item.Key] = baseline
				manifestItems[item.Key] = manifestEntry(baseline, m)
				p.ProcessedBytes += item.Bytes
				unsaved++
				shouldSave := unsaved >= 500 || time.Since(lastSave) >= 60*time.Second
				shouldProgress := shouldSave || time.Since(lastProgress) >= 2*time.Second
				processedNow := p.ProcessedBytes
				s.mu.Lock()
				if s.liveBytes != nil {
					s.liveBytes[p.ID] = processedNow
				}
				if s.liveActivity != nil {
					act := s.liveActivity[p.ID]
					act.Phase = "uploading"
					act.FilesDone++
					act.CurrentFile = item.Path
					act.Detail = fmt.Sprintf("Uploaded %d / %d files", act.FilesDone, act.FilesTotal)
					s.liveActivity[p.ID] = act
				}
				s.mu.Unlock()
				if shouldSave {
					if saveErr := s.savePlan(workCtx, p); saveErr != nil {
						if errors.Is(saveErr, catalog.ErrBusy) || errors.Is(saveErr, context.DeadlineExceeded) {
							// Transient SQLite busy during a periodic checkpoint must not
							// abort a long-running parallel upload; retry on the next tick.
							slog.Warn("drive sync periodic checkpoint skipped; will retry", "plan", p.ID, "error", saveErr)
							lastSave = time.Now()
						} else {
							planMu.Unlock()
							recordErr(saveErr)
							return
						}
					} else {
						lastSave = time.Now()
						unsaved = 0
					}
				}
				if shouldProgress {
					lastProgress = time.Now()
				}
				planMu.Unlock()
				if shouldProgress && progress != nil {
					if err := progress(processedNow); err != nil && !errors.Is(err, catalog.ErrBusy) && !errors.Is(err, context.DeadlineExceeded) {
						recordErr(err)
						return
					}
				}
			}
		}()
	}
	for _, item := range items {
		select {
		case jobsCh <- item:
		case <-workCtx.Done():
		}
		if workCtx.Err() != nil {
			break
		}
	}
	close(jobsCh)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if unsaved > 0 {
		if err := s.savePlan(ctx, p); err != nil {
			return err
		}
		if progress != nil {
			if err := progress(p.ProcessedBytes); err != nil {
				return err
			}
		}
	}
	return nil
}

// runParallelRenames executes approved in-place Google Drive renames across a
// bounded worker pool (max 4 to stay gentle on Drive write quotas), avoiding
// per-file full-tree walks and checkpointing periodically.
func (s *Service) runParallelRenames(
	ctx context.Context,
	p *Plan,
	sel Selection,
	items []Item,
	workers int,
	provider Provider,
	next map[string]Baseline,
	manifestItems map[string]ManifestItem,
	progress func(int64) error,
) error {
	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()

	var (
		planMu       sync.Mutex
		errMu        sync.Mutex
		firstErr     error
		unsaved      int
		lastSave     = time.Now()
		lastProgress = time.Now()
		lastPermit   time.Time
		permitMu     sync.Mutex
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancelWork()
		}
		errMu.Unlock()
	}
	fastPermit := func() error {
		permitMu.Lock()
		defer permitMu.Unlock()
		if time.Since(lastPermit) < 5*time.Second {
			return workCtx.Err()
		}
		if err := s.permit(workCtx, sel, p.Epoch); err != nil {
			return err
		}
		lastPermit = time.Now()
		return nil
	}

	jobsCh := make(chan Item, workers*2)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobsCh {
				if workCtx.Err() != nil {
					return
				}
				if err := fastPermit(); err != nil {
					recordErr(err)
					return
				}
				planMu.Lock()
				checkpoint := p.Progress[item.Key]
				if checkpoint.Intent == "" {
					checkpoint.Intent = uuid.NewString()
					p.Progress[item.Key] = checkpoint
				}
				planMu.Unlock()

				var renamed driveprovider.File
				var renameErr error
				for attempt := range 4 {
					if attempt > 0 {
						select {
						case <-workCtx.Done():
							return
						case <-time.After(time.Duration(attempt) * time.Second):
						}
					}
					current, gErr := provider.Get(workCtx, item.Remote.ID)
					if gErr != nil {
						renameErr = gErr
						var pe *driveprovider.Error
						if errors.As(gErr, &pe) && (pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					if current.Name == path.Base(item.Path) && current.AppProperties[driveprovider.OperationKey] == checkpoint.Intent {
						renamed = current
						renameErr = nil
						break
					}
					etag := item.Remote.ETag
					if etag == "" {
						if !sameListedRemote(*item.Remote, current) {
							renameErr = ErrReview
							break
						}
						etag = current.ETag
					}
					f, rErr := provider.Rename(workCtx, item.Remote.ID, etag, path.Base(item.Path), checkpoint.Intent)
					if rErr != nil {
						renameErr = rErr
						var pe *driveprovider.Error
						if errors.As(rErr, &pe) && (pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					if f.Name != path.Base(item.Path) {
						renameErr = ErrReview
						break
					}
					renamed = f
					renameErr = nil
					break
				}
				if renameErr != nil {
					recordErr(renameErr)
					return
				}

				baseline := baselineFor(item, *item.Local, renamed.ID, item.LocalHash, item.LocalMetadataHash, renamed.Name)
				m := itemMetadata(item, "rename-remote")
				baseline.Metadata = &m
				checkpoint.RemoteID = renamed.ID
				checkpoint.State = "verified"
				checkpoint.Bytes = item.Bytes
				checkpoint.Result = &baseline
				checkpoint.Metadata = &m

				planMu.Lock()
				p.Progress[item.Key] = checkpoint
				next[item.Key] = baseline
				manifestItems[item.Key] = manifestEntry(baseline, m)
				p.ProcessedBytes += item.Bytes
				unsaved++
				shouldSave := unsaved >= 250 || time.Since(lastSave) >= 30*time.Second
				shouldProgress := shouldSave || time.Since(lastProgress) >= 2*time.Second
				processedNow := p.ProcessedBytes
				s.mu.Lock()
				if s.liveBytes != nil {
					s.liveBytes[p.ID] = processedNow
				}
				if s.liveActivity != nil {
					act := s.liveActivity[p.ID]
					act.Phase = "uploading"
					act.FilesDone++
					act.CurrentFile = item.Path
					act.Detail = fmt.Sprintf("Renamed %d / %d files on Google Drive", act.FilesDone, act.FilesTotal)
					s.liveActivity[p.ID] = act
				}
				s.mu.Unlock()
				if shouldSave {
					if saveErr := s.savePlan(workCtx, p); saveErr != nil {
						if errors.Is(saveErr, catalog.ErrBusy) || errors.Is(saveErr, context.DeadlineExceeded) {
							lastSave = time.Now()
						} else {
							planMu.Unlock()
							recordErr(saveErr)
							return
						}
					} else {
						lastSave = time.Now()
						unsaved = 0
					}
				}
				if shouldProgress {
					lastProgress = time.Now()
				}
				planMu.Unlock()
				if shouldProgress && progress != nil {
					if err := progress(processedNow); err != nil && !errors.Is(err, catalog.ErrBusy) && !errors.Is(err, context.DeadlineExceeded) {
						recordErr(err)
						return
					}
				}
			}
		}()
	}
	for _, item := range items {
		select {
		case jobsCh <- item:
		case <-workCtx.Done():
		}
		if workCtx.Err() != nil {
			break
		}
	}
	close(jobsCh)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if unsaved > 0 {
		if err := s.savePlan(ctx, p); err != nil {
			return err
		}
		if progress != nil {
			if err := progress(p.ProcessedBytes); err != nil {
				return err
			}
		}
	}
	return nil
}

// runParallelTrashes executes approved Google Drive trash operations across a
// bounded worker pool (max 4), checkpointing periodically and updating live
// progress telemetry.
func (s *Service) runParallelTrashes(
	ctx context.Context,
	p *Plan,
	sel Selection,
	items []Item,
	workers int,
	provider Provider,
	next map[string]Baseline,
	manifestItems map[string]ManifestItem,
	progress func(int64) error,
) error {
	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()

	var (
		planMu       sync.Mutex
		errMu        sync.Mutex
		firstErr     error
		unsaved      int
		lastSave     = time.Now()
		lastProgress = time.Now()
		lastPermit   time.Time
		permitMu     sync.Mutex
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancelWork()
		}
		errMu.Unlock()
	}
	fastPermit := func() error {
		permitMu.Lock()
		defer permitMu.Unlock()
		if time.Since(lastPermit) < 5*time.Second {
			return workCtx.Err()
		}
		if err := s.permit(workCtx, sel, p.Epoch); err != nil {
			return err
		}
		lastPermit = time.Now()
		return nil
	}

	jobsCh := make(chan Item, workers*2)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobsCh {
				if workCtx.Err() != nil {
					return
				}
				if err := fastPermit(); err != nil {
					recordErr(err)
					return
				}
				planMu.Lock()
				checkpoint := p.Progress[item.Key]
				if checkpoint.Intent == "" {
					checkpoint.Intent = uuid.NewString()
					p.Progress[item.Key] = checkpoint
				}
				planMu.Unlock()

				var trashErr error
				for attempt := range 4 {
					if attempt > 0 {
						select {
						case <-workCtx.Done():
							return
						case <-time.After(time.Duration(attempt) * time.Second):
						}
					}
					current, gErr := provider.Get(workCtx, item.Remote.ID)
					if gErr != nil {
						trashErr = gErr
						var pe *driveprovider.Error
						if errors.As(gErr, &pe) && (pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					if current.Trashed {
						trashErr = nil
						break
					}
					etag := item.Remote.ETag
					if etag == "" {
						if !sameListedRemote(*item.Remote, current) {
							trashErr = ErrReview
							break
						}
						etag = current.ETag
					}
					f, tErr := provider.Trash(workCtx, item.Remote.ID, etag, checkpoint.Intent)
					if tErr != nil {
						trashErr = tErr
						var pe *driveprovider.Error
						if errors.As(tErr, &pe) && (pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					if !f.Trashed {
						trashErr = ErrReview
						break
					}
					trashErr = nil
					break
				}
				if trashErr != nil {
					recordErr(trashErr)
					return
				}

				planMu.Lock()
				checkpoint.State = "verified"
				checkpoint.Bytes = item.Bytes
				if item.Classification == "remote_duplicate" {
					checkpoint.Result = nil
					delete(next, item.Key)
					delete(manifestItems, item.Key)
				} else {
					baseline := *item.Baseline
					baseline.Tombstone = true
					m := itemMetadata(item, "trash-remote")
					if baseline.Metadata != nil {
						m = *baseline.Metadata
					}
					baseline.Metadata = &m
					checkpoint.Result = &baseline
					checkpoint.Metadata = &m
					next[item.Key] = baseline
					manifestItems[item.Key] = manifestEntry(baseline, m)
				}
				p.Progress[item.Key] = checkpoint
				p.ProcessedBytes += item.Bytes
				unsaved++
				shouldSave := unsaved >= 250 || time.Since(lastSave) >= 30*time.Second
				shouldProgress := shouldSave || time.Since(lastProgress) >= 2*time.Second
				processedNow := p.ProcessedBytes
				s.mu.Lock()
				if s.liveBytes != nil {
					s.liveBytes[p.ID] = processedNow
				}
				if s.liveActivity != nil {
					act := s.liveActivity[p.ID]
					act.Phase = "uploading"
					act.FilesDone++
					act.CurrentFile = item.Path
					act.Detail = fmt.Sprintf("Trashed %d / %d redundant Drive files", act.FilesDone, act.FilesTotal)
					s.liveActivity[p.ID] = act
				}
				s.mu.Unlock()
				if shouldSave {
					if saveErr := s.savePlan(workCtx, p); saveErr != nil {
						if errors.Is(saveErr, catalog.ErrBusy) || errors.Is(saveErr, context.DeadlineExceeded) {
							lastSave = time.Now()
						} else {
							planMu.Unlock()
							recordErr(saveErr)
							return
						}
					} else {
						lastSave = time.Now()
						unsaved = 0
					}
				}
				if shouldProgress {
					lastProgress = time.Now()
				}
				planMu.Unlock()
				if shouldProgress && progress != nil {
					if err := progress(processedNow); err != nil && !errors.Is(err, catalog.ErrBusy) && !errors.Is(err, context.DeadlineExceeded) {
						recordErr(err)
						return
					}
				}
			}
		}()
	}
	for _, item := range items {
		select {
		case jobsCh <- item:
		case <-workCtx.Done():
		}
		if workCtx.Err() != nil {
			break
		}
	}
	close(jobsCh)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if unsaved > 0 {
		if err := s.savePlan(ctx, p); err != nil {
			return err
		}
		if progress != nil {
			if err := progress(p.ProcessedBytes); err != nil {
				return err
			}
		}
	}
	return nil
}

// runParallelMetadataUpdates verifies and checkpoints metadata-only keep-local
// items (whose file bytes on Drive already match LocalHash) concurrently
// without re-walking the entire Drive folder or persisting the full plan blob
// on every single file. Full remote tree & manifest verification still runs
// before manifest publication.
func (s *Service) runParallelMetadataUpdates(
	ctx context.Context,
	p *Plan,
	sel Selection,
	items []Item,
	workers int,
	provider Provider,
	folderTree *remoteFolderTree,
	next map[string]Baseline,
	manifestItems map[string]ManifestItem,
	progress func(int64) error,
) error {
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return err
	}
	identities, err := s.cfg.Store.DriveMetadataIdentities(ctx, sel.ID)
	if err != nil {
		return err
	}
	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()

	var planMu sync.Mutex
	var firstErr error
	var errOnce sync.Once
	recordErr := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			cancelWork()
		})
	}

	fastPermit := func() error {
		return s.permit(workCtx, sel, p.Epoch)
	}

	jobsCh := make(chan Item)
	lastSave := time.Now()
	lastProgress := time.Now()
	unsaved := 0

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobsCh {
				if workCtx.Err() != nil {
					return
				}
				if err := fastPermit(); err != nil {
					recordErr(err)
					return
				}
				if !within(sel.Subpath, item.Local.Path) {
					recordErr(ErrReview)
					return
				}
				sig, err := root.Source.Inspect(item.Local.Path)
				if err != nil {
					recordErr(err)
					return
				}
				if !source.Matches(sig, item.Local.Signature) {
					recordErr(ErrReview)
					return
				}
				localMeta, err := s.metadataWithIdentities(workCtx, sel, *item.Local, identities)
				if err != nil {
					recordErr(err)
					return
				}
				if !strings.HasSuffix(item.Key, ":sidecar") && digest(localMeta) != item.LocalMetadataHash {
					recordErr(ErrReview)
					return
				}

				planMu.Lock()
				checkpoint := p.Progress[item.Key]
				if checkpoint.Intent == "" {
					checkpoint.Intent = uuid.NewString()
					p.Progress[item.Key] = checkpoint
				}
				planMu.Unlock()

				var remoteErr error
				for attempt := range 4 {
					if attempt > 0 {
						select {
						case <-workCtx.Done():
							return
						case <-time.After(time.Duration(attempt) * time.Second):
						}
					}
					f, gErr := provider.Get(workCtx, item.Remote.ID)
					if gErr != nil {
						remoteErr = gErr
						var pe *driveprovider.Error
						if errors.As(gErr, &pe) && (pe.Kind == driveprovider.Quota || pe.Kind == driveprovider.Transport || pe.Kind == driveprovider.Incomplete) {
							continue
						}
						break
					}
					inTree := len(f.Parents) == 1 && (f.Parents[0] == sel.FolderID || (folderTree != nil && folderTree.hasID(f.Parents[0])))
					if (!sameListedRemote(*item.Remote, f) || f.Trashed) && f.AppProperties[driveprovider.OperationKey] != checkpoint.Intent || !inTree {
						remoteErr = ErrReview
						break
					}
					remoteErr = nil
					break
				}
				if remoteErr != nil {
					recordErr(remoteErr)
					return
				}

				baseline := baselineFor(item, *item.Local, item.Remote.ID, item.LocalHash, item.LocalMetadataHash, item.Remote.Name)
				m := itemMetadata(item, "keep-local")
				baseline.Metadata = &m
				checkpoint.State = "verified"
				checkpoint.Bytes = item.Bytes
				checkpoint.Result = &baseline
				checkpoint.Metadata = &m

				planMu.Lock()
				p.Progress[item.Key] = checkpoint
				next[item.Key] = baseline
				manifestItems[item.Key] = manifestEntry(baseline, m)
				p.ProcessedBytes += item.Bytes
				unsaved++
				shouldSave := unsaved >= 250 || time.Since(lastSave) >= 30*time.Second
				shouldProgress := shouldSave || time.Since(lastProgress) >= 2*time.Second
				processedNow := p.ProcessedBytes
				s.mu.Lock()
				if s.liveBytes != nil {
					s.liveBytes[p.ID] = processedNow
				}
				if s.liveActivity != nil {
					act := s.liveActivity[p.ID]
					act.Phase = "uploading"
					act.FilesDone++
					act.CurrentFile = item.Path
					act.Detail = fmt.Sprintf("Updated metadata for %d / %d files", act.FilesDone, act.FilesTotal)
					s.liveActivity[p.ID] = act
				}
				s.mu.Unlock()
				if shouldSave {
					if saveErr := s.savePlan(workCtx, p); saveErr != nil {
						if errors.Is(saveErr, catalog.ErrBusy) || errors.Is(saveErr, context.DeadlineExceeded) {
							lastSave = time.Now()
						} else {
							planMu.Unlock()
							recordErr(saveErr)
							return
						}
					} else {
						lastSave = time.Now()
						unsaved = 0
					}
				}
				if shouldProgress {
					lastProgress = time.Now()
				}
				planMu.Unlock()
				if shouldProgress && progress != nil {
					if err := progress(processedNow); err != nil && !errors.Is(err, catalog.ErrBusy) && !errors.Is(err, context.DeadlineExceeded) {
						recordErr(err)
						return
					}
				}
			}
		}()
	}
	for _, item := range items {
		select {
		case jobsCh <- item:
		case <-workCtx.Done():
		}
		if workCtx.Err() != nil {
			break
		}
	}
	close(jobsCh)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if unsaved > 0 {
		if err := s.savePlan(ctx, p); err != nil {
			return err
		}
		if progress != nil {
			if err := progress(p.ProcessedBytes); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) capabilityPath(plan, key string) string {
	return filepath.Join(s.cfg.SecretDirectory, "upload-"+hash([]byte(plan+":"+key))+".secret")
}
func (s *Service) readCapability(plan, key string) (string, error) {
	name := s.capabilityPath(plan, key)
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 8192 {
		return "", ErrReview
	}
	data, err := os.ReadFile(name)
	return string(data), err
}
func (s *Service) writeCapability(plan, key, value string) error {
	name := s.capabilityPath(plan, key)
	if value == "" {
		err := os.Remove(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(value) > 8192 {
		return ErrUnsupported
	}
	stage := filepath.Join(s.cfg.SecretDirectory, "."+uuid.NewString()+".secret")
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	_, err = f.WriteString(value)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(stage, name); err != nil {
		return err
	}
	dir, err := os.Open(s.cfg.SecretDirectory)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (s *Service) download(ctx context.Context, p *Plan, sel Selection, i Item, provider Provider, separate bool, permit func() error) (Baseline, bool, error) {
	if i.Remote == nil || s.cfg.Inspect == nil || s.cfg.Operations == nil {
		return Baseline{}, false, ErrUnsupported
	}
	if strings.EqualFold(path.Ext(i.Remote.Name), ".xmp") {
		return s.downloadSidecar(ctx, p, sel, i, provider, permit)
	}
	checkpoint := p.Progress[i.Key]
	needStage := checkpoint.OperationID == ""
	if checkpoint.UploadID != "" {
		u, err := s.cfg.Store.Upload(ctx, checkpoint.UploadID)
		if err != nil && !errors.Is(err, catalog.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
			return Baseline{}, false, err
		}
		needStage = err != nil || u.State != "complete"
	}
	if needStage {
		data, verified, err := downloadRemote(ctx, provider, *i.Remote, MaxFileBytes)
		if err != nil {
			return Baseline{}, false, err
		}
		plain, isObf, deobfErr := deobfuscateBytes(data)
		if deobfErr != nil || (isObfuscatedName(i.Remote.Name) && !isObf) || hash(plain) != i.RemoteHash || !sameListedRemote(*i.Remote, verified) {
			return Baseline{}, false, ErrReview
		}
		if err := permit(); err != nil {
			return Baseline{}, false, err
		}
		if checkpoint.UploadID == "" {
			checkpoint.UploadID = uuid.NewString()
			checkpoint.OperationID = uuid.NewString()
			p.Progress[i.Key] = checkpoint
			if err := s.savePlan(ctx, p); err != nil {
				return Baseline{}, false, err
			}
		}
		stageName := i.Remote.Name
		if isObf && i.Path != "" {
			stageName = path.Base(i.Path)
		}
		if err := s.stageDownload(ctx, checkpoint.UploadID, stageName, plain); err != nil {
			return Baseline{}, false, err
		}
	}
	op, err := s.cfg.Store.Operation(ctx, checkpoint.OperationID)
	if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		u, err := s.cfg.Store.Upload(ctx, checkpoint.UploadID)
		if err != nil {
			return Baseline{}, false, err
		}
		stage, err := source.UploadRoot(s.cfg.Library, false)
		if err != nil {
			return Baseline{}, false, err
		}
		if u.Signature == nil || u.State != "complete" {
			return Baseline{}, false, ErrReview
		}
		x, err := s.cfg.Inspect(ctx, stage, stagedName(u), *u.Signature)
		if err != nil {
			return Baseline{}, false, err
		}
		x.Format, err = canonicalPayloadFormat(x.Format)
		if err != nil {
			return Baseline{}, false, err
		}
		var target *catalog.ID
		if !separate && i.Local != nil {
			photo := i.Local.Photo
			target = &photo
		}
		var targetVersion *catalog.ID
		if (!separate || i.Local == nil) && sel.Relationships && i.Metadata != nil && i.Metadata.Version != nil {
			for _, other := range p.Items {
				if other.Key == i.Key || other.Metadata == nil || other.Metadata.Version == nil || other.Metadata.Version.Photo != i.Metadata.Version.Photo {
					continue
				}
				if previous := p.Progress[other.Key]; previous.Result != nil && !previous.Result.Tombstone {
					photo := previous.Result.Photo
					target = &photo
					if other.Metadata.Version.Version == i.Metadata.Version.Version {
						version := previous.Result.Version
						targetVersion = &version
						break
					}
				}
			}
		}
		var f catalog.OperationFile
		if targetVersion != nil {
			f, err = s.cfg.Store.ReserveDriveRepresentation(ctx, sel.RootID, strings.TrimSuffix(i.Remote.Name, path.Ext(i.Remote.Name)), x, *target, *targetVersion)
		} else {
			f, err = s.cfg.Store.ReserveImport(ctx, sel.RootID, strings.TrimSuffix(i.Remote.Name, path.Ext(i.Remote.Name)), x, target)
		}
		if err != nil {
			return Baseline{}, false, err
		}

		f.Upload = u.ID
		f.Source = stagedName(u)
		f.Signature = *u.Signature
		f.SHA256 = u.SHA256
		f.OriginalName = i.Remote.Name
		f.Extraction = x
		date, err := s.cfg.Store.ImportDate(ctx, x, i.Remote.Name)
		if err != nil {
			return Baseline{}, false, err
		}
		photo := *f.Photo
		if target != nil {
			photo = *target
		}
		namedVersion := *f.Version
		if f.TargetVersion != nil {
			namedVersion = *f.TargetVersion
		}
		named := organize.File{Photo: photo, Version: namedVersion, Representation: *f.Representation, ID: *f.File, Root: sel.RootID, VersionNumber: f.VersionNumber, Revision: 1, Path: i.Remote.Name, Format: x.Format, Signature: *u.Signature, SHA256: u.SHA256, Date: date}
		root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
		if err != nil {
			return Baseline{}, false, err
		}
		native, err := organize.Build([]organize.File{named}, organize.Options{Prefix: sel.Subpath, BaseBytes: len(root.Source.Path) + 1, NameBytes: 255, PathBytes: 1023, LabelOriginal: true})
		if err != nil || len(native.Items) != 1 || len(native.Items[0].Errors) > 0 {
			return Baseline{}, false, errors.Join(ErrReview, err)
		}
		f.Destination = native.Items[0].Destination
		operationPaths(&f, checkpoint.OperationID)
		revision, err := s.cfg.Store.CatalogRevision(ctx)
		if err != nil {
			return Baseline{}, false, err
		}
		op, err = s.cfg.Store.CreateOperation(ctx, catalog.Operation{ID: checkpoint.OperationID, RequestHash: digest(struct{ Plan, Key string }{p.ID, i.Key}), Mode: "copy", Plan: catalog.OperationPlan{Destination: root, Files: []catalog.OperationFile{f}}}, revision)
		if err != nil {
			return Baseline{}, false, err
		}
	} else if err != nil {
		return Baseline{}, false, err
	}
	if op.State != "completed" {
		return Baseline{}, true, nil
	}
	if len(op.Plan.Files) != 1 || op.Plan.Files[0].File == nil {
		return Baseline{}, false, ErrReview
	}
	f := op.Plan.Files[0]
	if f.TargetVersion != nil {
		f.Version = f.TargetVersion
	}
	if err := permit(); err != nil {
		return Baseline{}, false, err
	}
	if checkpoint.State != "metadata_applied" {
		incoming := i.Metadata
		if separate && i.Local != nil && incoming != nil {
			// Keep-both creates a new photo: annotation identities must not
			// transfer or overwrite the original photo's provenance mappings.
			cloned := *incoming
			cloned.Comments = append([]SyncComment(nil), incoming.Comments...)
			cloned.People = append([]SyncFace(nil), incoming.People...)
			if incoming.Version != nil {
				version := *incoming.Version
				version.Photo = clonedRelationshipID(sel.ID + ":" + p.ID + ":" + i.Key + ":photo:" + version.Photo)
				version.Version = clonedRelationshipID(sel.ID + ":" + p.ID + ":" + i.Key + ":version:" + version.Version)
				version.Representation = clonedRelationshipID(sel.ID + ":" + p.ID + ":" + i.Key + ":representation:" + version.Representation)
				cloned.Version = &version
			}
			for j := range cloned.Comments {
				cloned.Comments[j].ID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(sel.ID+":"+p.ID+":"+i.Key+":comment:"+cloned.Comments[j].ID)).String()
			}
			for j := range cloned.People {
				cloned.People[j].ID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(sel.ID+":"+p.ID+":"+i.Key+":face:"+cloned.People[j].ID)).String()
			}
			incoming = &cloned
		}
		if err := s.mergeMetadata(ctx, sel, *f.File, incoming, func() error {
			return s.guardOriginalAnnotations(ctx, sel, p, i)
		}); err != nil {
			return Baseline{}, false, err
		}
		photo := *f.Photo
		if f.TargetPhoto != nil {
			photo = *f.TargetPhoto
		}
		if i.Metadata != nil && i.Metadata.Version != nil {
			adjustRelatedVersions(p, photo, *f.Version, *f.File, *i.Metadata.Version)
		}
		checkpoint.State = "metadata_applied"
		p.Progress[i.Key] = checkpoint
		if err := s.savePlan(ctx, p); err != nil {
			return Baseline{}, false, err
		}
	}
	photo := *f.Photo
	if f.TargetPhoto != nil {
		photo = *f.TargetPhoto
	}
	local := catalog.PlanningFile{ID: *f.File, Photo: photo, Version: *f.Version, Representation: *f.Representation, Path: f.Destination}
	meta, err := s.metadata(ctx, sel, local)
	if err != nil {
		return Baseline{}, false, err
	}
	checkpoint = p.Progress[i.Key]
	checkpoint.Metadata = &meta
	p.Progress[i.Key] = checkpoint
	b := Baseline{Key: i.Key, Path: f.Destination, RemoteID: i.Remote.ID, Hash: i.RemoteHash, MetadataHash: digest(meta), RemoteName: i.Remote.Name, File: *f.File, Photo: photo, Version: *f.Version, Bytes: f.Signature.Size, Metadata: &meta}
	return b, false, nil
}
func clonedRelationshipID(seed string) string {
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(seed))
	token, _ := catalog.EncodeID(int64(binary.BigEndian.Uint64(id[:8])>>1 | 1))
	return string(token)
}

func operationPaths(f *catalog.OperationFile, id string) {
	f.Temporary = path.Join(path.Dir(f.Destination), ".piclib-"+id+"-1.part")
	f.Recovery = path.Join(".piclib-recovery", id, "1", path.Base(f.Source))
	f.UndoRecovery = path.Join(".piclib-recovery", id, "undo-1", path.Base(f.Destination))
}
func (s *Service) stageDownload(ctx context.Context, id, name string, data []byte) error {
	u, err := s.cfg.Store.Upload(ctx, id)
	if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		u = catalog.Upload{ID: id, Name: name, SHA256: hash(data), Bytes: int64(len(data)), Expires: time.Now().Add(24 * time.Hour).Unix()}
		if err := s.cfg.Store.CreateUpload(ctx, u); err != nil {
			return err
		}
		u, err = s.cfg.Store.Upload(ctx, id)
	}
	if err != nil {
		return err
	}
	if u.State == "complete" {
		return nil
	}
	root, err := source.UploadRoot(s.cfg.Library, true)
	if err != nil {
		return err
	}
	if actual, err := root.Inspect(stagedName(u)); err == nil {
		if actual.Size < u.Offset || actual.Size > u.Bytes || u.Signature != nil && !source.SameObject(actual, *u.Signature) {
			return ErrReview
		}
		check, err := (&source.Verifier{}).Verify(ctx, root, stagedName(u), actual, nil)
		if err != nil {
			return err
		}
		if check.SHA256 != hash(data[:actual.Size]) {
			return ErrReview
		}
		if actual.Size != u.Offset || u.Signature == nil || !source.Matches(actual, *u.Signature) {
			if err := s.cfg.Store.AdvanceUpload(ctx, u, actual.Size, actual); err != nil {
				return err
			}
			u.Offset = actual.Size
			u.Signature = &actual
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for u.Offset < u.Bytes {
		next := min(u.Offset+8<<20, u.Bytes)
		chunk := data[u.Offset:next]
		sig, err := root.StageChunk(ctx, stagedName(u), u.Signature, u.Offset, int64(len(chunk)), hash(chunk), bytes.NewReader(chunk))
		if err != nil {
			return err
		}
		if err := s.point("download_chunk"); err != nil {
			return err
		}
		if err := s.cfg.Store.AdvanceUpload(ctx, u, next, sig); err != nil {
			return err
		}
		u.Offset = next
		u.Signature = &sig
	}
	return s.cfg.Store.CompleteUpload(ctx, u, hash(data))
}
func stagedName(u catalog.Upload) string { return u.ID + strings.ToLower(path.Ext(u.Name)) }

func (s *Service) mergeMetadata(ctx context.Context, sel Selection, file catalog.ID, m *Metadata, guard func() error) error {
	if m == nil {
		return nil
	}
	// Capture the clock before the final metadata guard, not after it: an
	// intervening local edit must fail the native transaction's clock CAS.
	revision, err := s.cfg.Store.CatalogRevision(ctx)
	if err != nil {
		return err
	}
	if guard != nil {
		if err := guard(); err != nil {
			return err
		}
	}
	if err := validateMetadata(*m); err != nil {
		return err
	}
	in := catalog.DriveMetadata{}
	if !sel.Comments && len(m.Comments) > 0 || !sel.Albums && len(m.Albums) > 0 || !sel.People && len(m.People) > 0 || !sel.Relationships && m.Version != nil || !sel.Tags && m.Tags != nil {
		return ErrReview
	}
	if m.Tags != nil {
		tags := []catalog.DriveTag{}
		for _, tag := range *m.Tags {
			tags = append(tags, catalog.DriveTag{ID: tag.ID, Label: tag.Label})
		}
		in.Tags = &tags
	}
	for _, c := range m.Comments {
		in.Comments = append(in.Comments, catalog.DriveComment{ID: c.ID, Source: c.Source, Format: c.Format, Author: c.Author, Deleted: c.Deleted, VersionScoped: c.VersionScoped})
	}
	for _, a := range m.Albums {
		in.Albums = append(in.Albums, catalog.DriveAlbum{ID: a.ID, Name: a.Name, Description: a.Description})
	}
	for _, f := range m.People {
		var region geometry.Rect
		if err := json.Unmarshal(f.Region, &region); err != nil {
			return err
		}
		in.Faces = append(in.Faces, catalog.DriveFace{ID: f.ID, Person: f.Person, Name: f.Name, State: f.State, Region: region})
	}
	if m.Version != nil {
		in.VersionTitle = &m.Version.Title
		in.Preferred = m.Version.Preferred
		in.Role = m.Version.Role
		in.Position = m.Version.Position
		in.PreferredRepresentation = m.Version.PreferredRepresentation
		in.SourcePhoto = m.Version.Photo
		in.SourceVersion = m.Version.Version
		in.SourceRepresentation = m.Version.Representation
	}
	return s.cfg.Store.MergeDriveMetadata(ctx, sel.ID, file, revision, in)
}
func (s *Service) moveLocal(ctx context.Context, sel Selection, i Item, dest string, recovery bool, permit func() error) (source.Signature, error) {
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return source.Signature{}, err
	}
	sig, err := root.Source.Inspect(dest)
	if err == nil {
		if !source.SameObject(sig, i.Local.Signature) {
			return sig, ErrReview
		}
		check, err := (&source.Verifier{}).Verify(ctx, root.Source, dest, sig, nil)
		if err != nil || check.SHA256 != i.LocalHash {
			return sig, errors.Join(ErrReview, err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		sig, err = root.Source.RecoverRename(ctx, i.Path, dest, i.Local.Signature, i.LocalHash, permit)
		if err != nil {
			return sig, err
		}
	} else {
		return sig, err
	}
	if err := s.point("local_renamed"); err != nil {
		return sig, err
	}
	return sig, s.cfg.Store.CommitDriveMove(ctx, sel.RootID, sel.RootRevision, i.Local.ID, i.Local.Revision, i.Path, dest, i.LocalHash, sig, recovery)
}
