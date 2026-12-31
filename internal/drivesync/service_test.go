package drivesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

type fakeDrive struct {
	mu            sync.Mutex
	files         map[string]driveprovider.File
	data          map[string][]byte
	next, uploads int
	listError     error
	ambiguous     bool
	uploadError   error
	onUpload      func()
	beforePersist func()
}

func newFakeDrive() *fakeDrive {
	return &fakeDrive{files: map[string]driveprovider.File{"folder": {ID: "folder", Name: "Disposable", MIMEType: driveprovider.FolderMIME, OwnedByMe: true, ETag: `"folder-1"`, Capabilities: driveprovider.Capabilities{CanEdit: true}}}, data: map[string][]byte{}}
}
func (f *fakeDrive) Identity(context.Context) (driveprovider.Identity, error) {
	return driveprovider.Identity{PermissionID: "account"}, nil
}
func (f *fakeDrive) GenerateID(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	return fmt.Sprintf("generated_%d", f.next), nil
}
func (f *fakeDrive) CreateFolder(ctx context.Context, id, name, parent, intent string) (driveprovider.File, error) {
	if err := ctx.Err(); err != nil {
		return driveprovider.File{}, err
	}
	if parent == "root" {
		// Under drive.file, files.get("root") returns 404; top-level folders must omit parent.
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.NotFound}
	}
	if parent == "" {
		parent = "root"
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	file := driveprovider.File{ID: id, Name: name, MIMEType: driveprovider.FolderMIME, OwnedByMe: true, Parents: []string{parent}, ETag: `"folder-new"`, AppProperties: map[string]string{driveprovider.OperationKey: intent}, Capabilities: driveprovider.Capabilities{CanEdit: true}}
	f.files[id] = file
	return file, nil
}
func (f *fakeDrive) Get(ctx context.Context, id string) (driveprovider.File, error) {
	if err := ctx.Err(); err != nil {
		return driveprovider.File{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[id]
	if !ok {
		return v, &driveprovider.Error{Kind: driveprovider.NotFound}
	}
	return v, nil
}
func (f *fakeDrive) ListAll(ctx context.Context, parent string) ([]driveprovider.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listError != nil {
		return nil, f.listError
	}
	out := []driveprovider.File{}
	for _, v := range f.files {
		if contains(v.Parents, parent) && !v.Trashed {
			out = append(out, v)
		}
	}
	return out, nil
}
func (f *fakeDrive) Upload(ctx context.Context, in driveprovider.UploadRequest) (driveprovider.File, error) {
	if err := ctx.Err(); err != nil {
		return driveprovider.File{}, err
	}
	if f.uploadError != nil {
		return driveprovider.File{}, f.uploadError
	}
	if f.beforePersist != nil {
		hook := f.beforePersist
		f.beforePersist = nil
		hook()
	}
	if in.PersistSession != nil {
		if err := in.PersistSession("https://www.googleapis.com/upload/test-capability"); err != nil {
			return driveprovider.File{}, err
		}
	}
	f.mu.Lock()
	if existing, ok := f.files[in.ID]; ok {
		if !in.Update || existing.ETag != in.ETag {
			f.mu.Unlock()
			return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict}
		}
	} else if in.Update {
		f.mu.Unlock()
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.NotFound}
	}
	f.uploads++
	out := driveprovider.File{ID: in.ID, Name: in.Name, MIMEType: in.MIMEType, Size: int64(len(in.Content)), Parents: []string{in.ParentID}, OwnedByMe: true, ETag: fmt.Sprintf(`"revision-%d"`, f.uploads), Version: int64(f.uploads), AppProperties: map[string]string{driveprovider.OperationKey: in.Intent}, Capabilities: driveprovider.Capabilities{CanDownload: true, CanEdit: true, CanTrash: true}}
	f.files[in.ID] = out
	f.data[in.ID] = append([]byte{}, in.Content...)
	ambiguous := f.ambiguous
	f.ambiguous = false
	hook := f.onUpload
	f.onUpload = nil
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if ambiguous {
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Transport}
	}
	return out, nil
}
func (f *fakeDrive) Download(ctx context.Context, id, etag string, max int64) ([]byte, driveprovider.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, driveprovider.File{}, err
	}
	if max < 0 || max > driveprovider.MaxContentBytes {
		return nil, driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Unsupported}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[id]
	if !ok {
		return nil, v, &driveprovider.Error{Kind: driveprovider.NotFound}
	}
	if etag != v.ETag {
		return nil, v, &driveprovider.Error{Kind: driveprovider.Conflict}
	}
	data := f.data[id]
	if int64(len(data)) > max {
		return nil, v, &driveprovider.Error{Kind: driveprovider.Invalid}
	}
	return append([]byte{}, data...), v, nil
}
func (f *fakeDrive) Rename(ctx context.Context, id, etag, name, intent string) (driveprovider.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.files[id]
	if v.ETag != etag {
		return v, &driveprovider.Error{Kind: driveprovider.Conflict}
	}
	v.Name = name
	v.ETag = `"renamed"`
	v.AppProperties = map[string]string{driveprovider.OperationKey: intent}
	f.files[id] = v
	return v, nil
}
func (f *fakeDrive) Trash(ctx context.Context, id, etag, intent string) (driveprovider.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.files[id]
	if v.ETag != etag {
		return v, &driveprovider.Error{Kind: driveprovider.Conflict}
	}
	v.Trashed = true
	v.ETag = `"trashed"`
	f.files[id] = v
	return v, nil
}

type syncFixture struct {
	service   *Service
	provider  *fakeDrive
	store     *catalog.Store
	ctx       context.Context
	root      catalog.AuthorizedRoot
	selection Selection
	base      string
}

func fixture(t *testing.T, local bool) *syncFixture {
	t.Helper()
	base := t.TempDir()
	library := filepath.Join(base, "library")
	store, err := catalog.Open(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	p, err := store.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := catalog.WithAuthority(context.Background(), catalog.Authority{Principal: p, Capability: catalog.AdminLibrary, Action: "Drive tests"})
	dir := filepath.Join(base, "managed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sr, err := source.Authorize(dir, library)
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.AuthorizeRoot(ctx, sr)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfigureRoot(ctx, root.ID, root.Revision, "managed", false); err != nil {
		t.Fatal(err)
	}
	root, err = store.AuthorizedRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAuthority(ctx, root.ID, root.Revision, true); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(base, "secrets")
	if err := os.Mkdir(secret, 0700); err != nil {
		t.Fatal(err)
	}
	engine := &operations.Engine{Store: store, Library: library}
	s, err := New(Config{Store: store, Library: library, SecretDirectory: secret, Operations: engine, Inspect: func(ctx context.Context, r source.Root, p string, sig source.Signature) (catalog.Extraction, error) {
		data := []byte{}
		err := (&source.Verifier{}).WithFile(ctx, r, p, sig, func(f *os.File) error { var err error; data, err = io.ReadAll(f); return err })
		if err != nil {
			return catalog.Extraction{}, err
		}
		if !strings.HasPrefix(string(data), "fixture:") {
			return catalog.Extraction{}, errors.New("invalid native photo")
		}
		format := "jpeg"
		if strings.HasSuffix(string(data), ":orf") {
			format = "orf"
		}
		return catalog.Extraction{Format: format, Width: 20, Height: 10, Metadata: json.RawMessage(`{"tags":{}}`)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	provider := newFakeDrive()
	s.provider = provider
	if _, err := s.save(ctx, "account", "account", 0, account{ID: "account", Connected: true, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if local {
		id := uuid.NewString()
		data := []byte("fixture:original photo")
		if err := s.stageDownload(ctx, id, "original.jpg", data); err != nil {
			t.Fatal(err)
		}
		u, err := store.Upload(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		x := catalog.Extraction{Format: "jpeg", Width: 20, Height: 10, Metadata: json.RawMessage(`{"tags":{}}`)}
		f, err := store.ReserveImport(ctx, root.ID, "Original", x, nil)
		if err != nil {
			t.Fatal(err)
		}
		opid := uuid.NewString()
		f.Upload = id
		f.Source = stagedName(u)
		f.Signature = *u.Signature
		f.SHA256 = hash(data)
		f.Destination = "Photos/original.jpg"
		f.Extraction = x
		operationPaths(&f, opid)
		rev, err := store.CatalogRevision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		op, err := store.CreateOperation(ctx, catalog.Operation{ID: opid, RequestHash: hash([]byte(opid)), Mode: "copy", Plan: catalog.OperationPlan{Destination: root, Files: []catalog.OperationFile{f}}}, rev)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := engine.Handler().Run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
	}
	sel, err := s.SaveSelection(ctx, Selection{RootID: root.ID, Subpath: "Photos", FolderID: "folder", Privacy: Privacy{OriginalMetadataConsent: true}})
	if err != nil {
		t.Fatal(err)
	}
	return &syncFixture{s, provider, store, ctx, root, sel, base}
}
func (f *syncFixture) approve(t *testing.T, p Plan, choice string) Plan {
	t.Helper()
	in := ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true}
	for _, i := range p.Items {
		c := choice
		if i.Classification == "in_sync" {
			c = "verify"
		}
		in.Decisions = append(in.Decisions, Decision{i.Key, c})
	}
	out, err := f.service.Apply(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPlanByteBreakdown(t *testing.T) {
	t.Parallel()
	p := Plan{
		Bytes: 1000,
		Items: []Item{
			{Key: "file:1", Classification: "in_sync", Bytes: 400},
			{Key: "file:2", Classification: "local_added", Bytes: 500},
			{Key: "remote:3", Classification: "remote_added", Bytes: 100},
		},
		Approval: &ApplyRequest{
			Decisions: []Decision{
				{Key: "file:1", Choice: "verify"},
				{Key: "file:2", Choice: "keep-local"},
				{Key: "remote:3", Choice: "skip"},
			},
		},
	}
	synced, transfer := p.ByteBreakdown()
	if synced != 400 || transfer != 500 {
		t.Fatalf("expected synced=400 transfer=500, got synced=%d transfer=%d", synced, transfer)
	}
	summary := summarizePlan(p)
	if len(summary.Items) != 0 || summary.SyncedBytes != 400 || summary.TransferBytes != 500 {
		t.Fatalf("summarizePlan lost breakdown: %+v", summary)
	}
	s2, t2 := summary.ByteBreakdown()
	if s2 != 400 || t2 != 500 {
		t.Fatalf("summarized ByteBreakdown mismatch: %d, %d", s2, t2)
	}
}

func TestUploadVerifiedManifestRestartAndIdempotence(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 || p.Items[0].Classification != "local_added" {
		t.Fatalf("first sync: %+v", p)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	status, err := f.service.Status(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Plans[0].State != "verified" || status.Selections[0].Generation != 1 {
		t.Fatalf("status: %+v", status)
	}
	if f.provider.uploads != 2 {
		t.Fatalf("want payload then manifest, uploads=%d", f.provider.uploads)
	}
	p, err = f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 || p.Items[0].Classification != "in_sync" {
		t.Fatalf("roundtrip: %+v", p.Items)
	}
	// A new service instance consumes persisted plans and mappings, not memory.
	restarted := &Service{cfg: f.service.cfg, provider: f.provider, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	p, err = restarted.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Items[0].Classification != "in_sync" {
		t.Fatalf("restart lost baseline: %+v", p.Items)
	}
	plans, err := restarted.History(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, plan := range plans {
		if plan.State == "verified" {
			found = true
			if err := restarted.Run(f.ctx, plan.ID, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatal("verified run not persisted")
	}
	if f.provider.uploads != 2 {
		t.Fatal("verified plan retried network mutation")
	}
}
func TestAmbiguousUploadReconcilesStableIDBeforeRetry(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	f.provider.ambiguous = true
	if err := f.service.Run(f.ctx, p.ID, nil); err == nil {
		t.Fatal("ambiguous response reported success")
	}
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Baseline) != 0 {
		t.Fatal("partial run advanced baseline")
	}
	restarted := &Service{cfg: f.service.cfg, provider: f.provider, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	saved, err := restarted.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	saved.RetryAt = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	if err := restarted.savePlan(f.ctx, &saved); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if f.provider.uploads != 2 {
		t.Fatalf("ambiguous retry duplicated payload: %d", f.provider.uploads)
	}
	files, err := f.provider.ListAll(f.ctx, "folder")
	if err != nil || len(files) != 2 {
		t.Fatalf("inventory=%+v %v", files, err)
	}
}
func TestIncompleteInventoryAndSourceChangeNeverMutate(t *testing.T) {
	for _, name := range []string{"partial-list", "local-change", "stale-approval", "revoked-root", "disconnect"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, true)
			p, err := f.service.Preview(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "partial-list":
				f.provider.listError = &driveprovider.Error{Kind: driveprovider.Incomplete}
				if _, err := f.service.Preview(f.ctx, f.selection.ID); err == nil {
					t.Fatal("accepted incomplete inventory")
				}
				return
			case "local-change":
				if err := os.WriteFile(filepath.Join(f.root.Source.Path, p.Items[0].Path), []byte("fixture:external change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "stale-approval":
				p.Snapshot = strings.Repeat("0", 64)
			case "revoked-root":
				if err := f.store.RevokeRoot(f.ctx, f.root.ID, f.root.Revision); err != nil {
					t.Fatal(err)
				}
			case "disconnect":
				if err := f.service.Disconnect(f.ctx); err != nil {
					t.Fatal(err)
				}
			}
			_, err = f.service.Apply(f.ctx, ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true, Decisions: []Decision{{p.Items[0].Key, "keep-local"}}})
			if err == nil {
				t.Fatal("stale authorization or source accepted")
			}
			if f.provider.uploads != 0 {
				t.Fatal("failed review mutated remote")
			}
		})
	}
}
func TestRemoteDownloadUsesNativeRecoverableImportAndPreservesORF(t *testing.T) {
	f := fixture(t, false)
	data := []byte("fixture:remote raw untouched:orf")
	f.provider.files["remote_raw"] = driveprovider.File{ID: "remote_raw", Name: "camera.ORF", MIMEType: "application/octet-stream", Parents: []string{"folder"}, Size: int64(len(data)), OwnedByMe: true, ETag: `"raw-1"`, Capabilities: driveprovider.Capabilities{CanDownload: true}}
	f.provider.data["remote_raw"] = data
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Items[0].Classification != "remote_added" {
		t.Fatalf("bad plan: %+v", p.Items)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	p, err = f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "awaiting_import" {
		t.Fatalf("state=%s", p.State)
	}
	for _, checkpoint := range p.Progress {
		if checkpoint.OperationID == "" {
			continue
		}
		op, err := f.store.Operation(f.ctx, checkpoint.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.cfg.Operations.Handler().Run(f.ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range sel.Baseline {
		actual, err := os.ReadFile(filepath.Join(f.root.Source.Path, b.Path))
		if err != nil || string(actual) != string(data) {
			t.Fatalf("ORF bytes rewritten: %q %v", actual, err)
		}
		if !strings.HasPrefix(b.Path, "Photos/") {
			t.Fatal("escaped selected subtree")
		}
	}
}
func TestDTOsNeverContainCredentialsOrOperationalPaths(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	out, err := f.service.Status(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{f.base, "test-capability", "Principal", "password_hash", "baselines", "remoteFile", "localFile", "Checkpoints", "access_token", "refresh_token"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("public DTO leaked %s", forbidden)
		}
	}
}

func TestSetUploadRateLimitValidationAndPersistence(t *testing.T) {
	f := fixture(t, false)
	for _, invalid := range []int64{-1, 1024, MaxUploadBytesPerSec + 1} {
		if _, err := f.service.SetUploadRateLimit(f.ctx, invalid); !errors.Is(err, catalog.ErrInvariant) {
			t.Fatalf("expected ErrInvariant for rate %d, got %v", invalid, err)
		}
	}
	status, err := f.service.SetUploadRateLimit(f.ctx, 2<<20)
	if err != nil || status.UploadBytesPerSec != 2<<20 {
		t.Fatalf("SetUploadRateLimit(2 MiB/s) = (%+v, %v)", status, err)
	}
	reloaded, err := f.service.Status(f.ctx)
	if err != nil || reloaded.UploadBytesPerSec != 2<<20 {
		t.Fatalf("persisted rate limit lost: %+v %v", reloaded, err)
	}
	unlimited, err := f.service.SetUploadRateLimit(f.ctx, 0)
	if err != nil || unlimited.UploadBytesPerSec != 0 {
		t.Fatalf("SetUploadRateLimit(0) = (%+v, %v)", unlimited, err)
	}
}
