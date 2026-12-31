package drivesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/organize"
)

const oauthConfigFile = "oauth-client.json"

func (s *Service) resolveSecretDirectory() (string, error) {
	library, err := filepath.Abs(s.cfg.Library)
	if err != nil {
		return "", err
	}
	library, err = filepath.EvalSymlinks(library)
	if err != nil {
		return "", err
	}
	dir := s.cfg.SecretDirectory
	if dir == "" {
		dir = filepath.Join(filepath.Dir(library), ".piclib-drive-"+hash([]byte(library))[:24])
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%w: Drive secret directory must be an absolute path", catalog.ErrInvariant)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil || parent != filepath.Clean(filepath.Dir(dir)) {
		return "", errors.New("Drive secret parent directory must exist and be canonical")
	}
	rel, err := filepath.Rel(library, dir)
	if err != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%w: Drive secret directory must be outside the library directory", catalog.ErrInvariant)
	}
	return dir, nil
}

func (s *Service) ensureSecretDirectory() (string, error) {
	dir, err := s.resolveSecretDirectory()
	if err != nil {
		return "", err
	}
	library, err := filepath.Abs(s.cfg.Library)
	if err != nil {
		return "", err
	}
	library, err = filepath.EvalSymlinks(library)
	if err != nil {
		return "", err
	}
	if err := s.cfg.Store.RegisterDriveProtectedPath(context.Background(), dir); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	secret, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(library, secret)
	if err != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%w: resolved Drive secret directory must be outside the library directory", catalog.ErrInvariant)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || secret != filepath.Clean(dir) {
		return "", errors.New("Drive secret directory must be private, canonical and outside library")
	}
	s.cfg.SecretDirectory = dir
	return dir, nil
}

func (s *Service) buildOAuth(c *driveprovider.Config) (*driveprovider.OAuth, error) {
	if s.cfg.OAuthRedirectURI != "" {
		return driveprovider.NewOAuthWithRedirect(c, s.cfg.HTTPClient, s.cfg.OAuthRedirectURI)
	}
	return driveprovider.NewOAuth(c, s.cfg.HTTPClient)
}

// New requires trusted local OAuth configuration and a private credential
// directory outside the library. Without SecretDirectory it uses a private
// library sibling, keyed by canonical library path. Credentials are only loaded
// after owner authorization. Empty configuration leaves sync unavailable until
// configured by the local desktop admin.
func New(cfg Config) (*Service, error) {
	if cfg.Store == nil || cfg.Library == "" {
		return nil, fmt.Errorf("%w: Drive sync requires a catalog store and library path", catalog.ErrInvariant)
	}
	s := &Service{cfg: cfg, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	configPath := cfg.OAuthConfigPath
	if configPath == "" {
		dir, err := s.resolveSecretDirectory()
		if err != nil {
			return s, nil
		}
		savedPath := filepath.Join(dir, oauthConfigFile)
		if info, statErr := os.Lstat(savedPath); statErr != nil || !info.Mode().IsRegular() {
			return s, nil
		}
		configPath = savedPath
	} else if !filepath.IsAbs(configPath) {
		return nil, fmt.Errorf("%w: Drive OAuth config path must be absolute", catalog.ErrInvariant)
	}
	if _, err := s.ensureSecretDirectory(); err != nil {
		return nil, err
	}
	c, err := driveprovider.Load(configPath)
	if err != nil {
		return nil, err
	}
	s.oauth, err = s.buildOAuth(c)
	return s, err
}

// ConfigureOAuth validates and stores Google OAuth client credentials in the
// private sibling secret directory (outside the catalog/library) and activates
// OAuth live without requiring a restart.
func (s *Service) ConfigureOAuth(ctx context.Context, rawJSON []byte, clientID, clientSecret string) error {
	if err := s.owner(ctx); err != nil {
		return err
	}
	payload := []byte(strings.TrimSpace(string(rawJSON)))
	if len(payload) == 0 {
		var err error
		payload, err = driveprovider.BuildInstalledConfig(clientID, clientSecret)
		if err != nil {
			return err
		}
	}
	c, err := driveprovider.LoadBytes(payload)
	if err != nil {
		return err
	}
	oauth, err := s.buildOAuth(c)
	if err != nil {
		return err
	}
	dir, err := s.ensureSecretDirectory()
	if err != nil {
		return err
	}
	if err := s.Disconnect(ctx); err != nil && !errors.Is(err, ErrDisconnected) {
		return err
	}
	target := filepath.Join(dir, oauthConfigFile)
	tmp, err := os.CreateTemp(dir, ".oauth-client-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	s.mu.Lock()
	s.oauth = oauth
	s.flows = map[string]pendingFlow{}
	s.mu.Unlock()
	return nil
}

// ClearOAuth disconnects any active Drive session, removes GUI-saved OAuth
// credentials from the private secret directory, and disables Drive OAuth.
func (s *Service) ClearOAuth(ctx context.Context) error {
	if err := s.owner(ctx); err != nil {
		return err
	}
	if err := s.Disconnect(ctx); err != nil && !errors.Is(err, ErrDisconnected) {
		return err
	}
	if dir, err := s.resolveSecretDirectory(); err == nil {
		if err := os.Remove(filepath.Join(dir, oauthConfigFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.mu.Lock()
	s.oauth = nil
	s.flows = map[string]pendingFlow{}
	s.mu.Unlock()
	return nil
}

// Close cancels active transfers and clears in-memory credentials even when
// saving a refreshed credential to its protected store fails.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, cancel := range s.running {
		cancel()
	}
	var result error
	if s.session != nil {
		result = s.persistSecret(s.session)
		s.session.Close()
	}
	s.session = nil
	s.provider = nil
	s.flows = map[string]pendingFlow{}
	return result
}

func (s *Service) owner(ctx context.Context) error {
	return s.cfg.Store.CheckDriveAuthority(ctx, "", 0)
}
func (s *Service) persistCurrent() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return nil
	}
	return s.persistSecret(s.session)
}
func (s *Service) point(name string) error {
	if s.cfg.Fault != nil {
		return s.cfg.Fault(name)
	}
	return nil
}
func hash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func digest(v any) string     { b, _ := json.Marshal(v); return hash(b) }
func (s *Service) records(ctx context.Context, kind string) ([]catalog.DriveRecord, error) {
	return s.cfg.Store.DriveRecords(ctx, kind)
}
func (s *Service) loadAccount(ctx context.Context) (account, int64, error) {
	rows, err := s.records(ctx, "account")
	if err != nil {
		return account{}, 0, err
	}
	for _, row := range rows {
		if row.ID == "account" {
			var a account
			err = json.Unmarshal(row.Data, &a)
			return a, row.Revision, err
		}
	}
	return account{}, 0, nil
}
func (s *Service) save(ctx context.Context, kind, id string, rev int64, v any) (int64, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	return s.cfg.Store.SaveDriveRecord(ctx, catalog.DriveRecord{Kind: kind, ID: id, Revision: rev, Data: data})
}
func (s *Service) selections(ctx context.Context) ([]Selection, error) {
	rows, err := s.records(ctx, "selection")
	if err != nil {
		return nil, err
	}
	out := []Selection{}
	for _, r := range rows {
		var d selectionDisk
		if err := json.Unmarshal(r.Data, &d); err != nil {
			return nil, err
		}
		d.Selection.Baseline = d.Baselines
		d.Selection.ManifestID = d.Manifest
		d.Selection.ManifestETag = d.ManifestRevision
		d.Selection.Superseded = d.Superseded
		d.Selection.revision = r.Revision
		out = append(out, d.Selection)
	}
	return out, nil
}
func (s *Service) selection(ctx context.Context, id string) (Selection, error) {
	list, err := s.selections(ctx)
	if err != nil {
		return Selection{}, err
	}
	for _, v := range list {
		if v.ID == id {
			return v, nil
		}
	}
	return Selection{}, catalog.ErrNotFound
}
func (s *Service) saveSelection(ctx context.Context, v *Selection) error {
	rev, err := s.save(ctx, "selection", v.ID, v.revision, selectionDocument(v))
	if err == nil {
		v.revision = rev
	}
	return err
}
func summarizePlan(p Plan) Plan {
	p.SyncedBytes, p.TransferBytes = p.ByteBreakdown()
	p.Items = nil
	p.Manifest = nil
	p.Approval = nil
	p.Progress = nil
	return p
}

func (s *Service) cachePlanSummary(p Plan) {
	s.mu.Lock()
	if s.planSummaries == nil {
		s.planSummaries = map[string]Plan{}
	}
	s.planSummaries[p.ID] = summarizePlan(p)
	s.mu.Unlock()
}

func compactTerminalPlan(p *Plan) bool {
	if len(p.Items) <= 500 {
		return false
	}
	if p.State != "superseded" && p.State != "verified" && p.State != "authorization_expired" && p.State != "needs_review" {
		return false
	}
	p.SyncedBytes, p.TransferBytes = p.ByteBreakdown()
	p.Items = []Item{}
	p.Progress = nil
	p.Approval = nil
	p.Manifest = nil
	return true
}

func (s *Service) setLiveActivity(planID string, act LiveActivity) {
	s.mu.Lock()
	if s.liveActivity == nil {
		s.liveActivity = map[string]LiveActivity{}
	}
	s.liveActivity[planID] = act
	s.mu.Unlock()
}

func (s *Service) savePlan(ctx context.Context, p *Plan) error {
	toSave := *p
	compactTerminalPlan(&toSave)
	d := planDocument(&toSave)
	rev, err := s.save(ctx, "plan", p.ID, p.revision, d)
	if err == nil {
		p.revision = rev
		s.cachePlanSummary(toSave)
	}
	return err
}
func decodePlanRecord(r catalog.DriveRecord) (Plan, error) {
	var d planDisk
	if err := json.Unmarshal(r.Data, &d); err != nil {
		return Plan{}, err
	}
	p := d.Plan
	p.Items = make([]Item, 0, len(d.Entries))
	outByKey := make(map[string]*Metadata, len(d.Entries))
	for _, i := range d.Entries {
		outgoing := i.Outgoing
		incoming := i.Incoming
		if i.IncomingSameOut && incoming == nil && outgoing != nil {
			copyMeta := *outgoing
			incoming = &copyMeta
		}
		common := i.Common
		if common != nil && common.Metadata == nil {
			if i.CommonSameOut && outgoing != nil {
				copyMeta := *outgoing
				common.Metadata = &copyMeta
			} else if i.CommonSameIn && incoming != nil {
				copyMeta := *incoming
				common.Metadata = &copyMeta
			}
		}
		i.Item.Local = i.LocalFile
		i.Item.Remote = i.RemoteFile
		i.Item.Metadata = incoming
		i.Item.LocalMetadata = outgoing
		if i.Item.IncomingMetadata == nil {
			i.Item.IncomingMetadata = incoming
		}
		if i.Item.OutgoingMetadata == nil {
			i.Item.OutgoingMetadata = outgoing
		}
		i.Item.Baseline = common
		if outgoing != nil {
			outByKey[i.Item.Key] = outgoing
		}
		p.Items = append(p.Items, i.Item)
	}
	if len(d.Checkpoints) > 0 {
		for key, cp := range d.Checkpoints {
			if cp.Result != nil && cp.ResultMetaSameOut && cp.Result.Metadata == nil {
				if out := outByKey[key]; out != nil {
					copyMeta := *out
					cp.Result.Metadata = &copyMeta
				}
			}
			if cp.MetaSameResult && cp.Metadata == nil && cp.Result != nil && cp.Result.Metadata != nil {
				copyMeta := *cp.Result.Metadata
				cp.Metadata = &copyMeta
			}
			cp.ResultMetaSameOut = false
			cp.MetaSameResult = false
			d.Checkpoints[key] = cp
		}
	}
	p.Epoch = d.AccountEpoch
	p.SelectionRevision = d.SelectionRev
	p.CatalogRevision = d.CatalogRev
	p.Manifest = d.RemoteManifest
	p.ManifestETag = d.RemoteManifestETag
	p.ManifestID = d.RemoteManifestID
	p.ManifestHash = d.RemoteManifestHash
	p.Approval = d.Approved
	if d.Checkpoints == nil {
		d.Checkpoints = map[string]Progress{}
	}
	p.Progress = d.Checkpoints
	p.Actor = d.Principal
	p.revision = r.Revision
	return p, nil
}

func (s *Service) History(ctx context.Context) ([]Plan, error) {
	rows, err := s.records(ctx, "plan")
	if err != nil {
		return nil, err
	}
	out := make([]Plan, 0, len(rows))
	for _, r := range rows {
		p, err := decodePlanRecord(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
func (s *Service) plan(ctx context.Context, id string) (Plan, error) {
	r, err := s.cfg.Store.DriveRecord(ctx, "plan", id)
	if err != nil {
		return Plan{}, err
	}
	return decodePlanRecord(r)
}

func effectiveUploadWorkers(n int) int {
	if n < 1 {
		return DefaultUploadWorkers
	}
	if n > MaxUploadWorkers {
		return MaxUploadWorkers
	}
	return n
}

func (s *Service) SetUploadWorkers(ctx context.Context, workers int) (Status, error) {
	if err := s.owner(ctx); err != nil {
		return Status{}, err
	}
	if workers < 1 || workers > MaxUploadWorkers {
		return Status{}, fmt.Errorf("%w: Drive upload workers must be between 1 and %d", catalog.ErrInvariant, MaxUploadWorkers)
	}
	a, rev, err := s.loadAccount(ctx)
	if err != nil {
		return Status{}, err
	}
	a.UploadWorkers = workers
	if _, err := s.save(ctx, "account", "account", rev, a); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	if client, ok := s.provider.(*driveprovider.Client); ok {
		client.SetTransferConcurrency(workers)
	}
	s.mu.Unlock()
	return s.Status(ctx)
}

func effectiveUploadRateLimit(bps int64) int64 {
	if bps <= 0 {
		return 0
	}
	if bps < MinUploadBytesPerSec {
		return MinUploadBytesPerSec
	}
	if bps > MaxUploadBytesPerSec {
		return MaxUploadBytesPerSec
	}
	return bps
}

func (s *Service) SetUploadRateLimit(ctx context.Context, bytesPerSec int64) (Status, error) {
	if err := s.owner(ctx); err != nil {
		return Status{}, err
	}
	if bytesPerSec != 0 && (bytesPerSec < MinUploadBytesPerSec || bytesPerSec > MaxUploadBytesPerSec) {
		return Status{}, fmt.Errorf("%w: Drive upload rate limit must be 0 (unlimited) or between %d and %d bytes/sec", catalog.ErrInvariant, MinUploadBytesPerSec, MaxUploadBytesPerSec)
	}
	a, rev, err := s.loadAccount(ctx)
	if err != nil {
		return Status{}, err
	}
	a.UploadBytesPerSec = bytesPerSec
	if _, err := s.save(ctx, "account", "account", rev, a); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	if client, ok := s.provider.(*driveprovider.Client); ok {
		client.SetUploadRateLimit(bytesPerSec)
	}
	s.mu.Unlock()
	return s.Status(ctx)
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	if err := s.owner(ctx); err != nil {
		return Status{}, err
	}
	a, _, err := s.loadAccount(ctx)
	if err != nil {
		return Status{}, err
	}
	out := Status{Configured: s.oauth != nil, Connected: a.Connected, Account: a.ID, UploadWorkers: effectiveUploadWorkers(a.UploadWorkers), MaxUploadWorkers: MaxUploadWorkers, UploadBytesPerSec: effectiveUploadRateLimit(a.UploadBytesPerSec), Limits: Limits{MaxFiles, MaxFileBytes, MaxRunBytes}, Warnings: []string{
		"Original bytes may disclose all embedded names, dates, locations and annotations, regardless of manifest choices.",
		"Flat owned My Drive folders only; no shared drives, shortcuts or Google native documents. At most 50,000 files, 128 MiB/file and 512 GiB/run; one preview or transfer run at a time.",
		"Transfers use bounded in-memory byte APIs, not end-to-end streaming: upload plus verified readback can retain two payload buffers (up to 256 MiB), with additional bounded provider/HTTP/decoder allocation overhead.",
		"At most 100 comments, albums and face regions per payload; XMP packets are at most 4 MiB. Incoming metadata is reviewed native catalog data, not a catalog restore.",
		"Version grouping, edition order, titles and preferred editions/representations are portable. Metadata omission does not delete existing catalog annotations or album memberships.",
		"Keep-remote payload changes import a new native version; prior local bytes remain intact but are excluded from this selection. Awaiting-import plans require retry after the native operation completes.",
		"Sync is not independent backup. Missing files never authorize deletion.",
		"Publication appends immutable hash-linked generations and rechecks the complete inventory before advancing a baseline; it is not a provider CAS. Concurrent forks stop sync rather than choosing a winner. History is bounded to 200 generations/100,000 remote objects, with no automatic garbage collection.",
		"Payload replacement retains old remote blobs. Approved trash affects the selected current object only; prior immutable generations and historical payloads remain recoverable.",
	}}
	out.Selections, err = s.selections(ctx)
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	initialized := s.summariesInit
	s.mu.Unlock()
	if !initialized {
		all, histErr := s.History(ctx)
		if histErr != nil {
			return out, histErr
		}
		s.mu.Lock()
		if s.planSummaries == nil {
			s.planSummaries = map[string]Plan{}
		}
		for _, p := range all {
			s.planSummaries[p.ID] = summarizePlan(p)
		}
		s.summariesInit = true
		s.mu.Unlock()
		// Compact any large historical plan blobs already on disk so future
		// startups read kilobytes instead of hundreds of megabytes. Any older
		// awaiting_review plan superseded by a newer plan for the same
		// selection is also marked superseded and compacted.
		latestBySel := map[string]string{}
		for _, p := range all {
			latestBySel[p.SelectionID] = p.ID
		}
		for _, p := range all {
			cp := p
			if cp.State == "awaiting_review" && latestBySel[cp.SelectionID] != cp.ID {
				cp.State = "superseded"
			}
			if compactTerminalPlan(&cp) {
				_ = s.savePlan(ctx, &cp)
			}
		}
	}
	s.mu.Lock()
	out.Plans = make([]Plan, 0, len(s.planSummaries))
	for _, p := range s.planSummaries {
		if live, ok := s.liveBytes[p.ID]; ok && live > p.ProcessedBytes {
			p.ProcessedBytes = live
		}
		if act, ok := s.liveActivity[p.ID]; ok {
			p.LivePhase = act.Phase
			p.LiveDetail = act.Detail
			p.LiveFilesDone = act.FilesDone
			p.LiveFilesTotal = act.FilesTotal
			p.LiveCurrentFile = act.CurrentFile
		}
		out.Plans = append(out.Plans, p)
	}
	s.mu.Unlock()
	for i := range out.Plans {
		p := &out.Plans[i]
		if (p.State == "queued" || p.State == "transferring" || p.State == "running") && p.JobID != "" {
			if job, jobErr := s.cfg.Store.Job(ctx, p.JobID); jobErr == nil {
				switch job.State {
				case "failed", "cancelled":
					p.State = "failed"
					if p.Error == "" {
						p.Error = "Background sync job " + job.State + "; retry or check the application log."
					}
				case "running":
					if p.State == "queued" {
						p.State = "transferring"
					}
				}
			}
		}
	}
	return out, nil
}

func (s *Service) BeginConnect(ctx context.Context, binding string) (string, error) {
	if err := s.owner(ctx); err != nil {
		return "", err
	}

	if s.oauth == nil {
		return "", ErrDisconnected
	}
	a, _ := catalog.ContextAuthority(ctx)
	account, _, err := s.loadAccount(ctx)
	if err != nil {
		return "", err
	}
	flow, link, err := s.oauth.Begin()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", ErrDisconnected
	}
	for k, v := range s.flows {
		if time.Now().After(v.expires) {
			delete(s.flows, k)
		}
	}
	if len(s.flows) >= 8 {
		return "", catalog.ErrBusy
	}
	s.flows[u.Query().Get("state")] = pendingFlow{flow: flow, binding: hash([]byte(binding)), actor: a.Principal.ID, revision: a.Principal.Revision, expires: time.Now().Add(10 * time.Minute), epoch: account.Epoch}
	return link, nil
}

// MatchesCallback lets an HTTP host recover the original, still-active owner
// session after a cross-site OAuth redirect omits its SameSite=Strict cookie.
// The host must independently revalidate that session before CompleteConnect.
func (s *Service) MatchesCallback(state, binding string, principal catalog.Principal) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	flow, ok := s.flows[state]
	return ok && flow.binding == hash([]byte(binding)) && flow.actor == principal.ID && flow.revision == principal.Revision && time.Now().Before(flow.expires)
}

func (s *Service) CompleteConnect(ctx context.Context, binding string, q url.Values) error {
	if err := s.owner(ctx); err != nil {
		return err
	}
	a, _ := catalog.ContextAuthority(ctx)
	s.mu.Lock()
	flow, ok := s.flows[q.Get("state")]
	if !ok || flow.binding != hash([]byte(binding)) || flow.actor != a.Principal.ID || flow.revision != a.Principal.Revision || time.Now().After(flow.expires) {
		s.mu.Unlock()
		return catalog.ErrForbidden
	}
	delete(s.flows, q.Get("state"))
	s.mu.Unlock()
	session, err := flow.flow.Complete(ctx, q)
	if err != nil {
		return err
	}
	// Native v2 conditions were independently live-proven; v2 validators are
	// never forwarded to v3 mutations (which ignored a genuinely stale tag).
	client, err := driveprovider.NewNativeV2(session, s.cfg.HTTPClient)
	if err != nil {
		session.Close()
		return err
	}
	identity, err := client.Identity(ctx)
	if err != nil {
		session.Close()
		return err
	}
	if err := s.owner(ctx); err != nil {
		session.Close()
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, rev, err := s.loadAccount(ctx)
	if err != nil || s.closed || old.Epoch != flow.epoch {
		session.Close()
		if err != nil {
			return err
		}
		return ErrDisconnected
	}
	for _, cancel := range s.running {
		cancel()
	}
	if s.session != nil {
		s.session.Close()
	}
	if err := s.persistSecret(session); err != nil {
		session.Close()
		return err
	}
	connected := account{ID: identity.PermissionID, Connected: true, Epoch: old.Epoch + 1}
	if old.ID == identity.PermissionID {
		connected.Folders = old.Folders
		connected.MyDriveRoot = old.MyDriveRoot
	}
	_, err = s.save(ctx, "account", "account", rev, connected)
	if err != nil {
		session.Close()
		s.session = nil
		s.provider = nil
		_ = os.Remove(filepath.Join(s.cfg.SecretDirectory, "drive.secret"))
		return err
	}
	session.SetOnRefresh(func(data []byte) { _ = s.writeSecretBytes(data) })
	s.session = session
	s.provider = client
	plans, err := s.History(ctx)
	if err != nil {
		return err
	}
	for _, plan := range plans {
		if err := s.cancelPlanJobs(ctx, plan); err != nil {
			return err
		}
	}
	selections, err := s.selections(ctx)
	if err != nil {
		return err
	}
	for i := range selections {
		selections[i].Enabled = false
		selections[i].State = "awaiting_reconfirmation"
		if err := s.saveSelection(ctx, &selections[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Disconnect(ctx context.Context) error {
	if err := s.owner(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.running {
		cancel()
	}
	a, rev, err := s.loadAccount(ctx)
	if err != nil {
		return err
	}
	a.Connected = false
	a.Epoch++
	if _, err := s.save(ctx, "account", "account", rev, a); err != nil {
		return err
	}
	if s.session != nil {
		s.session.Close()
	}
	s.session = nil
	s.provider = nil
	s.flows = map[string]pendingFlow{}
	if s.cfg.SecretDirectory != "" {
		if err := os.Remove(filepath.Join(s.cfg.SecretDirectory, "drive.secret")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		entries, err := os.ReadDir(s.cfg.SecretDirectory)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "upload-") && strings.HasSuffix(entry.Name(), ".secret") {
				if err := os.Remove(filepath.Join(s.cfg.SecretDirectory, entry.Name())); err != nil {
					return err
				}
			}
		}
	}
	plans, err := s.History(ctx)
	if err != nil {
		return err
	}
	for _, plan := range plans {
		if err := s.cancelPlanJobs(ctx, plan); err != nil {
			return err
		}
	}
	list, err := s.selections(ctx)
	if err != nil {
		return err
	}
	for i := range list {
		list[i].Enabled = false
		list[i].State = "disconnected"
		if err := s.saveSelection(ctx, &list[i]); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) persistSecret(session *driveprovider.Session) error {
	data, err := session.MarshalSecret()
	if err != nil {
		return err
	}
	defer clear(data)
	return s.writeSecretBytes(data)
}
func (s *Service) writeSecretBytes(data []byte) error {
	name := filepath.Join(s.cfg.SecretDirectory, "drive.secret")
	stage := filepath.Join(s.cfg.SecretDirectory, "."+uuid.NewString()+".secret")
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	_, err = f.Write(data)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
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
func (s *Service) client(ctx context.Context) (Provider, account, error) {
	a, _, err := s.loadAccount(ctx)
	if err != nil {
		return nil, a, err
	}
	if !a.Connected {
		return nil, a, ErrDisconnected
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, a, ErrDisconnected
	}
	if s.provider != nil {
		return s.provider, a, nil
	}
	if s.oauth == nil {
		return nil, a, ErrDisconnected
	}
	name := filepath.Join(s.cfg.SecretDirectory, "drive.secret")
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 16384 {
		return nil, a, ErrDisconnected
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, a, ErrDisconnected
	}
	defer clear(data)
	session, err := s.oauth.Restore(data)
	if err != nil {
		return nil, a, ErrDisconnected
	}
	client, err := driveprovider.NewNativeV2(session, s.cfg.HTTPClient)
	if err != nil {
		session.Close()
		return nil, a, err
	}
	client.SetTransferConcurrency(effectiveUploadWorkers(a.UploadWorkers))
	client.SetUploadRateLimit(effectiveUploadRateLimit(a.UploadBytesPerSec))
	identity, err := client.Identity(ctx)
	if err != nil {
		session.Close()
		return nil, a, err
	}
	if identity.PermissionID != a.ID {
		session.Close()
		return nil, a, ErrDisconnected
	}
	session.SetOnRefresh(func(data []byte) { _ = s.writeSecretBytes(data) })
	s.session = session
	s.provider = client
	return client, a, nil
}

func (s *Service) SaveSelection(ctx context.Context, in Selection) (Selection, error) {
	if err := s.owner(ctx); err != nil {
		return Selection{}, err
	}
	if in.ID == "" {
		in.ID = uuid.NewString()
	}
	if id, err := uuid.Parse(in.ID); err != nil || id.String() != in.ID {
		return Selection{}, fmt.Errorf("%w: Drive selection ID must be a canonical UUID", catalog.ErrInvariant)
	}
	if in.Subpath != "" {
		if err := sourcePath(in.Subpath); err != nil {
			return Selection{}, err
		}
	}
	if !in.OriginalMetadataConsent || in.FolderID == "" {
		return Selection{}, ErrReview
	}
	p, a, err := s.client(ctx)
	if err != nil {
		return Selection{}, err
	}
	root, err := s.cfg.Store.AuthorizedRoot(ctx, in.RootID)
	if err != nil {
		return Selection{}, err
	}
	if err := root.Source.Available(); err != nil {
		return Selection{}, err
	}
	state, err := root.Source.InspectDestination(ctx, []string{path.Join(in.Subpath, ".piclib-probe-"+uuid.NewString())})
	if err != nil {
		return Selection{}, err
	}
	if state.ReadOnly || len(state.Issues) > 0 {
		return Selection{}, ErrReview
	}
	if err := s.cfg.Store.CheckDriveAuthority(ctx, root.ID, root.Revision); err != nil {
		return Selection{}, err
	}
	folder, err := p.Get(ctx, in.FolderID)
	if err != nil {
		return Selection{}, err
	}
	if folder.MIMEType != "application/vnd.google-apps.folder" || folder.DriveID != "" || !folder.OwnedByMe || folder.Trashed || !folder.Capabilities.CanEdit {
		return Selection{}, ErrUnsupported
	}
	ancestors := []string{folder.ID}
	parent := folder
	for len(parent.Parents) > 0 {
		if len(ancestors) >= 64 || len(parent.Parents) != 1 {
			return Selection{}, ErrUnsupported
		}
		// The root ID comes only from a verified app-created top-level folder;
		// drive.file need not grant arbitrary root-folder metadata access.
		if a.MyDriveRoot != "" && parent.Parents[0] == a.MyDriveRoot {
			ancestors = append(ancestors, a.MyDriveRoot)
			break
		}
		parent, err = p.Get(ctx, parent.Parents[0])
		if err != nil {
			return Selection{}, err
		}
		for _, v := range ancestors {
			if v == parent.ID {
				return Selection{}, ErrUnsupported
			}
		}
		ancestors = append(ancestors, parent.ID)
	}
	list, err := s.selections(ctx)
	if err != nil {
		return Selection{}, err
	}
	for _, v := range list {
		if v.ID == in.ID {
			if v.Account != a.ID || v.RootID != in.RootID || v.Subpath != in.Subpath || v.FolderID != in.FolderID {
				return Selection{}, ErrReview
			}
			in.Baseline = v.Baseline
			in.ManifestID = v.ManifestID
			in.ManifestETag = v.ManifestETag
			in.Generation = v.Generation
			in.VerifiedAt = v.VerifiedAt
			in.CatalogBackupAt = v.CatalogBackupAt
			in.CatalogBackupBytes = v.CatalogBackupBytes
			in.Superseded = v.Superseded
			in.revision = v.revision
			continue
		}
		if v.RootID == in.RootID && overlaps(organize.CollisionKey(v.Subpath), organize.CollisionKey(in.Subpath)) {
			return Selection{}, catalog.ErrRootOverlap
		}
		if v.Account == a.ID && (contains(ancestors, v.FolderID) || contains(v.Ancestors, in.FolderID)) {
			return Selection{}, catalog.ErrRootOverlap
		}
	}
	if in.revision == 0 {
		files, err := p.ListAll(ctx, in.FolderID)
		if err != nil {
			return Selection{}, err
		}
		if len(files) != 0 {
			return Selection{}, fmt.Errorf("%w: a new selection requires an empty disposable/owned folder; unrelated remote content cannot be adopted", ErrReview)
		}
	}
	in.RootRevision = root.Revision
	in.Account = a.ID
	in.Enabled = true
	in.State = "awaiting_review"
	in.Ancestors = ancestors
	if err := s.persistCurrent(); err != nil {
		return Selection{}, err
	}
	err = s.saveSelection(ctx, &in)
	return in, err
}
func contains(v []string, k string) bool {
	for _, x := range v {
		if x == k {
			return true
		}
	}
	return false
}
func overlaps(a, b string) bool {
	return a == "" || b == "" || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
