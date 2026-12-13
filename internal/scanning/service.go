package scanning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

// Extractor must support concurrent calls with independently opened files.
type Extractor func(context.Context, *os.File) (catalog.Extraction, error)
type Service struct {
	warmMu          sync.Mutex
	warmCancel      context.CancelFunc
	warmDone        chan struct{}
	warmClosed      bool
	foreground      int
	lastForeground  time.Time
	warmChanged     chan struct{}
	notifyMu        sync.RWMutex
	cacheMu         sync.Mutex
	flights         map[string]*thumbnailFlight
	renderMu        sync.Mutex
	renderRevision  int64
	renderGate      imaging.PriorityGate
	Render          Renderer
	RenderPreview   Renderer
	previewVerifier source.Verifier
	thumbnails      chan struct{}
	Store           *catalog.Store
	Extract         Extractor
	Verifier        source.Verifier
	serial          chan struct{}
	notify          func()
}

func New(store *catalog.Store, extract Extractor) *Service {
	return &Service{Store: store, Extract: extract, serial: make(chan struct{}, 1), thumbnails: make(chan struct{}, 4*catalog.MaxThumbnailWorkers)}
}
func (s *Service) Bind(engine *jobs.Engine) {
	s.notifyMu.Lock()
	s.notify = engine.Notify
	s.notifyMu.Unlock()
}
func (s *Service) Handler() jobs.Handler {
	return jobs.Handler{Kind: catalog.ScanKind, Pool: "metadata", Timeout: 24 * time.Hour, Run: s.run}
}
func (s *Service) ClassifyArchive(ctx context.Context, root catalog.AuthorizedRoot, key string) (catalog.Job, error) {
	id, err := s.Store.CreateArchiveClassification(ctx, root, key)
	if err != nil {
		return catalog.Job{}, err
	}
	s.changed()
	return s.Store.Job(ctx, id)
}
func (s *Service) Start(ctx context.Context, rootID catalog.ID, key string, force bool) (catalog.Job, error) {
	return s.start(ctx, rootID, key, force, false, 0)
}

func (s *Service) StartDeviceRepair(ctx context.Context, rootID catalog.ID, key string, expectedRevision int64) (catalog.Job, error) {
	return s.start(ctx, rootID, key, true, true, expectedRevision)
}

func (s *Service) start(ctx context.Context, rootID catalog.ID, key string, force, repair bool, expectedRevision int64) (catalog.Job, error) {
	if s.Extract == nil {
		return catalog.Job{}, fmt.Errorf("image processor unavailable")
	}

	root, err := s.Store.AuthorizedRoot(ctx, rootID)
	if err != nil {
		return catalog.Job{}, err
	}
	if !root.Active || repair && root.Revision != expectedRevision {
		return catalog.Job{}, catalog.ErrConflict
	}
	if err := root.Source.Available(); err != nil {
		return catalog.Job{}, err
	}
	var id catalog.ID
	if repair {
		id, err = s.Store.CreateDeviceRepairScan(ctx, root, key)
	} else {
		id, err = s.Store.CreateScan(ctx, root, key, force)
	}
	if err != nil {
		return catalog.Job{}, err
	}
	s.changed()
	return s.Store.Job(ctx, id)
}
func (s *Service) StartCollection(ctx context.Context, scope catalog.CollectionScope, key string) (catalog.Job, error) {
	root, err := s.Store.AuthorizedRoot(ctx, scope.RootID)
	if err != nil {
		return catalog.Job{}, err
	}
	if !root.Active || s.Extract == nil {
		return catalog.Job{}, catalog.ErrConflict
	}
	boundary, err := root.Source.InspectCollection(ctx, scope.Path)
	if err != nil {
		return catalog.Job{}, err
	}
	if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
		return catalog.Job{}, fmt.Errorf("%w: collection evidence changed; rediscover and review", catalog.ErrConflict)
	}
	id, err := s.Store.CreateCollectionScan(ctx, root, key, scope)
	if err != nil {
		return catalog.Job{}, err
	}
	s.changed()
	return s.Store.Job(ctx, id)
}

func (s *Service) changed() {
	s.notifyMu.RLock()
	notify := s.notify
	s.notifyMu.RUnlock()
	if notify != nil {
		notify()
	}
}
func (s *Service) run(ctx context.Context, root source.Root, item catalog.JobItem, _ func(int64) error) (result source.Result, err error) {
	select {
	case s.serial <- struct{}{}:
	case <-ctx.Done():
		return result, ctx.Err()
	}
	defer func() { <-s.serial }()
	stage := "preparing"
	defer func() {
		if err != nil {
			slog.Warn("reference scan did not finish", "job_id", item.JobID, "stage", stage, "error", err)
			state := "failed"
			if errors.Is(err, context.Canceled) {
				state = "interrupted"
			}
			finish, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			current, lookup := s.Store.Scan(finish, item.JobID)
			code := source.Classify(err).Code
			if errors.Is(err, context.Canceled) {
				code = "interrupted"
			}
			err = errors.Join(err, lookup, s.Store.ScanStage(finish, item.JobID, state, code, current.InventoryComplete))
		}
		s.changed()
	}()
	settings, err := s.Store.ScanSettings(ctx)
	if err != nil {
		return result, err
	}
	if err = s.Store.BeginInventory(ctx, item.JobID); err != nil {
		return
	}
	run, err := s.Store.Scan(ctx, item.JobID)
	if err != nil {
		return
	}
	walk := func(ctx context.Context, visit func(source.Entry) error) error {
		return root.WalkCollections(ctx, visit, settings.Workers)
	}
	if run.CollectionID != "" {
		scope, lookup := s.Store.Collection(ctx, run.CollectionID)
		if lookup != nil {
			return result, lookup
		}
		if scope.State != "reviewed" || scope.RootRevision != run.RootRevision || scope.RootID != run.RootID || scope.Path != run.CollectionPath {
			return result, catalog.ErrConflict
		}
		boundary, probeErr := root.InspectCollection(ctx, scope.Path)
		if probeErr != nil {
			return result, probeErr
		}
		if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
			return result, catalog.ErrConflict
		}
		walk = func(ctx context.Context, visit func(source.Entry) error) error {
			if err := root.WalkTakeout(ctx, run.CollectionPath, visit, settings.Workers); err != nil {
				return err
			}
			boundary, err := root.InspectCollection(ctx, scope.Path)
			if err != nil {
				return err
			}
			if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
				return catalog.ErrConflict
			}
			return nil
		}
	}
	stage = "inventory and extraction"
	boundaries, err := s.processInventory(ctx, root, run, settings.Workers, walk)
	if err != nil {
		return result, err
	}
	if run.CollectionID == "" {
		rootOwned := false
		for _, boundary := range boundaries {
			rootOwned = rootOwned || boundary.Path == ""
		}
		if !rootOwned {
			fingerprint := sha256.Sum256([]byte(source.CollectionClassifier + ":ordinary"))
			err = s.Store.ObserveCollection(ctx, run, source.Collection{Path: "", Type: "ordinary", Classifier: source.CollectionClassifier, Evidence: "Unclaimed ordinary branches; nested collections are excluded", Fingerprint: hex.EncodeToString(fingerprint[:])})
			if err != nil {
				return result, err
			}
		}
		if err = s.Store.FinishCollectionInventory(ctx, run); err != nil {
			return result, err
		}
	}
	if run.ClassificationOnly {
		current, lookup := s.Store.AuthorizedRoot(ctx, run.RootID)
		if lookup != nil {
			return result, lookup
		}
		if !current.Active || current.Revision != run.RootRevision {
			return result, catalog.ErrConflict
		}
		err = s.Store.ScanStage(ctx, item.JobID, "completed", "", true)
		sum := sha256.Sum256([]byte(fmt.Sprintf("collections:%s:%d", run.JobID, run.Epoch)))
		result.SHA256 = hex.EncodeToString(sum[:])
		return
	}
	stage = "reading pending files"
	for {
		var entries []catalog.Discovery
		entries, err = s.Store.Discoveries(ctx, item.JobID, "", "pending")
		if err != nil {
			return
		}
		if len(entries) == 0 {
			break
		}
		if err = s.processEntries(ctx, root, run, entries, settings.Workers); err != nil {
			return
		}
	}
	stage = "checking absent files"
	var after catalog.ID
	for {
		var files []catalog.ObservedFile
		files, err = s.Store.UnseenFiles(ctx, run, after)
		if err != nil {
			return
		}
		if len(files) == 0 {
			break
		}
		probes := make([]error, len(files))
		if err = parallel(ctx, len(files), settings.Workers, func(ctx context.Context, index int) error {
			file := files[index]
			if run.CollectionID != "" && !catalog.WithinCollection(file.RelativePath, run.CollectionPath) {
				return nil
			}
			for _, boundary := range boundaries {
				if catalog.WithinCollection(file.RelativePath, boundary.Path) {
					return nil
				}
			}
			if err := root.Available(); err != nil {
				return err
			}
			_, probes[index] = root.Inspect(file.RelativePath)
			if probes[index] == nil {
				return &source.Failure{Code: "inventory_changed", Retryable: true}
			}
			if source.Classify(probes[index]).Code != "file_missing" {
				return probes[index]
			}
			return ctx.Err()
		}); err != nil {
			return
		}
		for index, file := range files {
			after = file.ID
			if probes[index] != nil {
				if err = s.Store.StageAbsent(ctx, run, file.ID); err != nil {
					return
				}
			}
		}
	}
	stage = "validating inventory"
	if err = s.Store.FinishInventory(ctx, run, root.Available); err != nil {
		return
	}
	stage = "reconciling absent files"
	s.changed()
	after = ""
	for {
		after, err = s.Store.ReconcileAbsentBatch(ctx, run, after, root.Available)
		if err != nil {
			return
		}
		s.changed()
		if after == "" {
			break
		}
	}
	stage = "relocating identities"
	if err = s.Store.RelocateStrongIdentities(ctx, run, func(path string, expected source.Signature) error {
		actual, err := root.Inspect(path)
		if err != nil {
			return err
		}
		if !source.Matches(actual, expected) {
			return &source.Failure{Code: "inventory_changed", Retryable: true}
		}
		return nil
	}); err != nil {
		return
	}
	stage = "publishing photos"
	after = ""
	for {
		var entries []catalog.Discovery
		entries, err = s.Store.Discoveries(ctx, item.JobID, after, "ready")
		if err != nil {
			return
		}
		if len(entries) == 0 {
			break
		}
		for _, entry := range entries {
			if err = ctx.Err(); err != nil {
				return
			}
			current, probe := root.Inspect(entry.Path)
			if probe != nil || !source.Matches(current, entry.Signature) {
				if probe == nil {
					probe = &source.Failure{Code: "source_changed"}
				}
				err = s.Store.ProcessDiscovery(ctx, entry, entry.SHA256, entry.Extraction, source.Classify(probe).Code)
			} else {
				err = s.reconcile(ctx, run, entry)
			}
			if err != nil {
				return
			}
			after = entry.ID
			s.changed()
		}
	}
	stage = "pairing RAW and JPEG"
	var pairAfter catalog.ID
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		if err = root.Available(); err != nil {
			return
		}
		var next catalog.ID
		_, next, err = s.Store.AutoPairBatch(ctx, run.RootID, pairAfter)
		if err != nil {
			return
		}
		s.changed()
		if next == "" {
			break
		}
		pairAfter = next
	}
	run, err = s.Store.Scan(ctx, item.JobID)
	if err != nil {
		return
	}
	state := "completed"
	if run.Failed > 0 || run.Review > 0 {
		state = "completed_with_errors"
	}
	stage = "completing"
	if err = s.Store.ScanStage(ctx, item.JobID, state, "", true); err != nil {
		return
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%d:%d", run.JobID, run.Epoch, state, run.Cataloged, run.Unchanged)))
	result.SHA256 = hex.EncodeToString(digest[:])
	return
}
func (s *Service) reconcile(ctx context.Context, run catalog.Scan, entry catalog.Discovery) error {
	at, err := s.Store.ObservedPath(ctx, run.RootID, entry.Path)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return err
	}
	repair := err == nil && run.RepairDeviceChanges && verifiedLegacyDeviceChange(at, entry)
	if err == nil && (source.SameFileIdentity(at.Signature, entry.Signature) || repair) {
		photo, err := s.Store.Photo(ctx, at.PhotoID)
		if err != nil {
			return err
		}
		if photo.Deleted {
			return s.Store.ReviewDiscovery(ctx, entry, "deleted_photo")
		}
		action := "identity"
		if repair {
			action = "verified_device_rebind"
		}
		if source.Matches(at.Signature, entry.Signature) && at.SHA256 == entry.SHA256 {
			action = "unchanged"
		}
		_, err = s.Store.CommitDiscovery(ctx, entry, &at, action)
		return err
	}
	if err == nil {
		return s.Store.ReviewDiscovery(ctx, entry, "replaced_path")
	}
	deleted, err := s.Store.DeletedDiscovery(ctx, entry)
	if err != nil {
		return err
	}
	if deleted {
		return s.Store.ReviewDiscovery(ctx, entry, "deleted_photo")
	}
	identities, err := s.Store.IdentityCandidates(ctx, entry)
	if err != nil {
		return err
	}
	if len(identities) == 1 && entry.Signature.Birth != 0 {
		old := identities[0]
		// If another cataloged path still exists, this is a copy/alias, not a move.
		grant, err := s.Store.AuthorizedRoot(ctx, old.RootID)
		if err != nil {
			return err
		}
		if grant.Active && grant.Source.Available() == nil {
			_, probe := grant.Source.Inspect(old.RelativePath)
			if probe != nil && source.Classify(probe).Code == "file_missing" {
				_, err = s.Store.CommitDiscovery(ctx, entry, &old, "same_volume_identity")
				return err
			}
		}
	}
	hashes, err := s.Store.HashCandidates(ctx, entry)
	if err != nil {
		return err
	}
	count, err := s.Store.HashDiscoveryCount(ctx, run, entry.SHA256)
	if err != nil {
		return err
	}
	if len(hashes) > 0 {
		if len(hashes) == 1 && count == 1 {
			old := hashes[0]
			grant, err := s.Store.AuthorizedRoot(ctx, old.RootID)
			if err != nil {
				return err
			}
			if grant.Active && grant.Source.Available() == nil {
				_, probe := grant.Source.Inspect(old.RelativePath)
				if probe != nil && source.Classify(probe).Code == "file_missing" {
					_, err = s.Store.CommitDiscovery(ctx, entry, &old, "unique_missing_full_hash")
					return err
				}
			}
		}
		return s.Store.ReviewDiscovery(ctx, entry, "ambiguous_missing_hash")
	}
	_, err = s.Store.CommitDiscovery(ctx, entry, nil, "discovered")
	return err
}

func verifiedLegacyDeviceChange(old catalog.ObservedFile, entry catalog.Discovery) bool {
	if old.Signature.VolumeUUID != "" || entry.Signature.VolumeUUID == "" ||
		old.Signature.Identity.Device == entry.Signature.Identity.Device ||
		old.Signature.Birth == 0 || old.Signature.Birth != entry.Signature.Birth ||
		old.SHA256 != entry.SHA256 || len(entry.SHA256) != 64 {
		return false
	}
	expected := old.Signature
	expected.Identity.Device = entry.Signature.Identity.Device
	expected.VolumeUUID = entry.Signature.VolumeUUID
	return source.Matches(entry.Signature, expected)
}

func (s *Service) Resolve(ctx context.Context, entryID, targetID catalog.ID, expected int64, asNew bool) (catalog.ID, error) {
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	select {
	case s.serial <- struct{}{}:
		defer func() { <-s.serial }()
	default:
		return "", catalog.ErrBusy
	}
	entry, err := s.Store.Discovery(ctx, entryID)
	if err != nil {
		return "", err
	}
	if entry.Revision != expected || entry.State != "review" {
		return "", catalog.ErrConflict
	}
	run, err := s.Store.Scan(ctx, entry.JobID)
	if err != nil {
		return "", err
	}
	if run.State != "completed_with_errors" && run.State != "completed" {
		return "", catalog.ErrConflict
	}
	root, err := s.Store.AuthorizedRoot(ctx, run.RootID)
	if err != nil {
		return "", err
	}
	if !root.Active || root.Revision != run.RootRevision {
		return "", catalog.ErrConflict
	}
	verified, err := s.Verifier.Verify(ctx, root.Source, entry.Path, entry.Signature, nil)
	if err != nil {
		return "", err
	}
	if verified.SHA256 != entry.SHA256 {
		return "", catalog.ErrConflict
	}
	var target *catalog.ObservedFile
	action := "new"
	if !asNew {
		file, err := s.Store.ObservedFile(ctx, targetID)
		if err != nil {
			return "", err
		}
		if file.Status != "missing" && !(file.RootID == run.RootID && file.RelativePath == entry.Path) {
			return "", catalog.ErrConflict
		}
		target = &file
		action = "manual_relink"
	}
	id, err := s.Store.CommitDiscovery(ctx, entry, target, action)
	if err == nil {
		s.changed()
	}
	return id, err
}
