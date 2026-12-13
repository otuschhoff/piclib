//go:build drivelive

package drivesync

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

// This opt-in gate restores an already-consented, expiring protected provider
// grant. Its privileged test-only account seed is NOT an OAuth/callback test.
// No production authentication shortcut or simulated HTTP transport is added.
func TestLiveGeneratedServiceNative(t *testing.T) {
	if os.Getenv("PICLIB_DRIVE_SERVICE_LIVE") != "generated-only" {
		t.Skip("explicit generated-only Drive Service live consent required")
	}
	for _, recoveryOnly := range []bool{false, true} {
		name := "roundtrip"
		if recoveryOnly {
			name = "recovery"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			liveGeneratedServiceScenario(t, recoveryOnly)
		})
	}
}

func liveGeneratedServiceScenario(t *testing.T, recoveryOnly bool) {
	t.Helper()
	configPath, cachePath, approved := os.Getenv("PICLIB_DRIVE_OAUTH_CONFIG"), os.Getenv("PICLIB_DRIVE_LIVE_CACHE"), os.Getenv("PICLIB_DRIVE_LIVE_ROOT")
	if configPath == "" || cachePath == "" || approved == "" {
		t.Fatal("trusted OAuth config, protected cached grant, and exact approved generated root required")
	}
	oauthConfig, err := driveprovider.Load(configPath)
	liveCheck(t, "trusted OAuth configuration", err)
	oauth, err := driveprovider.NewOAuth(oauthConfig, nil)
	liveCheck(t, "OAuth configuration", err)
	secret, grantExpires := liveCachedSecret(t, cachePath, approved)
	actorSession, err := oauth.Restore(secret)
	liveCheck(t, "restore approved provider grant", err)
	defer actorSession.Close()
	actor, err := driveprovider.NewNativeV2(actorSession, nil)
	liveCheck(t, "native conditional provider", err)
	deadline := time.Now().Add(23 * time.Minute)
	if grantExpires.Before(deadline) {
		deadline = grantExpires
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	parent, err := actor.Get(ctx, approved)
	liveCheck(t, "approved generated parent", err)
	if parent.ID != approved || !parent.OwnedByMe || parent.Trashed || parent.DriveID != "" || parent.MIMEType != driveprovider.FolderMIME || len(parent.Parents) != 1 {
		t.Fatal("approved root is not an owned, ordinary generated My Drive folder")
	}
	childID, err := actor.GenerateID(ctx)
	liveCheck(t, "allocate disposable child", err)
	child, err := actor.CreateFolder(ctx, childID, "Piclib generated SERVICE acceptance "+uuid.NewString(), approved, uuid.NewString())
	liveCheck(t, "create disposable child", err)
	t.Logf("generated-only Service folder: %s", child.ID)

	base := t.TempDir()
	library, managed, protected := filepath.Join(base, "library"), filepath.Join(base, "managed"), filepath.Join(base, "protected")
	liveCheck(t, "managed directory", os.Mkdir(managed, 0700))
	liveCheck(t, "protected directory", os.Mkdir(protected, 0700))
	store, err := catalog.Open(ctx, library)
	liveCheck(t, "native catalog", err)
	defer store.Close()
	principal, err := store.PrincipalByName(ctx, "owner")
	liveCheck(t, "native owner", err)
	ctx = catalog.WithAuthority(ctx, catalog.Authority{Principal: principal, Capability: catalog.AdminLibrary, Action: "explicit generated-only Service live acceptance"})
	src, err := source.Authorize(managed, library)
	liveCheck(t, "authorize generated managed root", err)
	root, err := store.AuthorizeRoot(ctx, src)
	liveCheck(t, "catalog generated root", err)
	liveCheck(t, "configure generated managed root", store.ConfigureRoot(ctx, root.ID, root.Revision, "managed", false))
	root, err = store.AuthorizedRoot(ctx, root.ID)
	liveCheck(t, "reload generated root", err)
	liveCheck(t, "enable generated write authority", store.SetWriteAuthority(ctx, root.ID, root.Revision, true))
	root, err = store.AuthorizedRoot(ctx, root.ID)
	liveCheck(t, "current generated write root", err)
	tools, err := imaging.New()
	liveCheck(t, "real native imaging", err)
	nativeInspections := atomic.Int64{}
	engine := &operations.Engine{Store: store, Library: library}
	cfg := Config{Store: store, Library: library, SecretDirectory: protected, OAuthConfigPath: configPath, Operations: engine,
		Inspect: func(ctx context.Context, root source.Root, name string, sig source.Signature) (out catalog.Extraction, err error) {
			err = (&source.Verifier{}).WithFile(ctx, root, name, sig, func(file *os.File) error {
				info, err := tools.ReadFileInfo(ctx, file)
				if err != nil {
					return err
				}
				if info.MetadataError != "" || !info.Metadata.Present || len(info.Metadata.Tags) == 0 {
					return errors.New("generated JPEG EXIF was not natively extracted")
				}
				format, err := canonicalPayloadFormat(info.Format)
				if err != nil {
					return err
				}
				raw, err := json.Marshal(info.Metadata)
				out = catalog.Extraction{Format: format, Width: info.Width, Height: info.Height, Metadata: raw}
				nativeInspections.Add(1)
				return err
			})
			return out, err
		}}
	service, err := New(cfg)
	liveCheck(t, "Service constructor", err)
	service.session, err = oauth.Restore(secret)
	liveCheck(t, "test-only protected session seed", err)
	service.provider, err = driveprovider.NewNativeV2(service.session, nil)
	liveCheck(t, "real Service provider", err)
	identity, err := service.provider.Identity(ctx)
	liveCheck(t, "real account identity", err)
	liveCheck(t, "persist protected session outside catalog", service.persistSecret(service.session))
	_, err = service.save(ctx, "account", "account", 0, account{ID: identity.PermissionID, Connected: true, Epoch: 1, MyDriveRoot: parent.Parents[0]})
	liveCheck(t, "test-only nonsecret account seed", err)
	audit := &livePublicationAudit{Client: service.provider.(*driveprovider.Client), uploads: map[string]bool{}, t: t}
	service.provider = audit
	selection, err := service.SaveSelection(ctx, Selection{RootID: root.ID, Subpath: "Live", FolderID: child.ID, Privacy: Privacy{OriginalMetadataConsent: true, Comments: true, Albums: true, Relationships: true}})
	liveCheck(t, "real empty-folder selection", err)
	var scheduler *jobs.Engine
	startJobs := func() {
		var err error
		handler := service.Handler()
		run := handler.Run
		handler.Run = func(ctx context.Context, root source.Root, item catalog.JobItem, progress func(int64) error) (source.Result, error) {
			ctx, cancel := context.WithDeadline(ctx, deadline)
			defer cancel()
			result, err := run(ctx, root, item, progress)
			if err != nil {
				audit.diagnostic(err)
				t.Logf("generated Service handler result: %v", err)
			}
			return result, err
		}
		scheduler, err = jobs.New(ctx, store, library, nil, engine.Handler(), handler)
		liveCheck(t, "real durable scheduler", err)
	}
	startJobs()
	defer func() { _ = scheduler.Close(); _ = service.Close() }()

	// Initial local content takes the same verified upload/native operation path
	// used by incoming downloads, before any Drive synchronization is approved.
	localBytes := liveJPEG(t, 11)
	uploadID := uuid.NewString()
	liveCheck(t, "stage generated native JPEG", service.stageDownload(ctx, uploadID, "local.jpg", localBytes))
	upload, err := store.Upload(ctx, uploadID)
	liveCheck(t, "staged native upload", err)
	uploadRoot, err := source.UploadRoot(library, false)
	liveCheck(t, "private upload source", err)
	extraction, err := cfg.Inspect(ctx, uploadRoot, stagedName(upload), *upload.Signature)
	liveCheck(t, "initial real native EXIF inspection", err)
	file, err := store.ReserveImport(ctx, root.ID, "Generated local edition", extraction, nil)
	liveCheck(t, "reserve native edition", err)
	operationID := uuid.NewString()
	file.Upload, file.Source, file.Signature, file.SHA256, file.Destination, file.Extraction = uploadID, stagedName(upload), *upload.Signature, hash(localBytes), "Live/local.jpg", extraction
	operationPaths(&file, operationID)
	revision, err := store.CatalogRevision(ctx)
	liveCheck(t, "native catalog revision", err)
	op, err := store.CreateOperation(ctx, catalog.Operation{ID: operationID, RequestHash: hash([]byte(operationID)), Mode: "copy", Plan: catalog.OperationPlan{Destination: root, Files: []catalog.OperationFile{file}}}, revision)
	liveCheck(t, "create recoverable native import", err)
	scheduler.Notify()
	liveWait(t, ctx, "initial native operation", func() (bool, error) {
		current, err := store.Operation(ctx, op.ID)
		return current.State == "completed", err
	})
	files, err := store.DriveFiles(ctx, root.ID, "Live")
	liveCheck(t, "native imported original", err)
	if len(files) != 1 {
		t.Fatal("initial native import did not publish exactly one instance")
	}
	photo, err := store.Photo(ctx, files[0].Photo)
	liveCheck(t, "native photo", err)
	comment, err := store.CreateComment(ctx, photo.ID, photo.Revision, catalog.CommentInput{Source: "Generated local comment", Readable: "Generated local comment", Format: "plain", Author: "owner"})
	liveCheck(t, "native generated comment", err)
	album, err := store.SaveAlbum(ctx, catalog.Album{Kind: "manual", Name: "Generated live album", Description: "Disposable fixture only"}, 0)
	liveCheck(t, "native generated album", err)
	liveCheck(t, "native album membership", store.EditAlbumMembers(ctx, album.ID, album.Revision, []catalog.ID{photo.ID}, "add"))
	photo, err = store.Photo(ctx, photo.ID)
	liveCheck(t, "native edition owner revision", err)
	liveCheck(t, "native edition title", store.EditVersion(ctx, photo.ID, files[0].Version, photo.Revision, "Generated native edition", true, nil))

	run := func(step, choice string, deletes, renames bool) Plan {
		t.Helper()
		p := livePreview(t, ctx, service, selection.ID)
		in := ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true, ApproveDeletes: deletes, ApproveRenames: renames}
		for _, item := range p.Items {
			chosen := choice
			if item.Classification == "in_sync" || item.Classification == "tombstone_verified" {
				chosen = "verify"
			}
			if !contains(item.Choices, chosen) {
				t.Fatalf("%s: classification %s does not allow reviewed %s", step, item.Classification, chosen)
			}
			in.Decisions = append(in.Decisions, Decision{item.Key, chosen})
		}
		_, err := service.Apply(ctx, in)
		liveCheck(t, step+" explicit apply", err)
		scheduler.Notify()
		liveComplete(t, ctx, service, scheduler, p.ID)
		t.Log(step + ": PASS")
		out, err := service.plan(ctx, p.ID)
		liveCheck(t, step+" durable plan", err)
		return out
	}
	run("native payload/comments/albums/edition upload and manifest-last", "keep-local", false, false)
	if recoveryOnly {
		sel, err := service.selection(ctx, selection.ID)
		liveCheck(t, "verified recovery mapping", err)
		if len(sel.Baseline) != 1 {
			t.Fatal("expected exactly one generated recovery original")
		}
		for _, baseline := range sel.Baseline {
			toRecover, _, err := liveRead(ctx, actor, baseline.RemoteID)
			liveCheck(t, "fresh generated remote actor trash snapshot", err)
			_, err = actor.Trash(ctx, toRecover.ID, toRecover.ETag, uuid.NewString())
			liveCheck(t, "generated remote actor trash", err)
			recoveredPlan := run("reviewed remote absence to verified local recovery", "recover-local", true, false)
			recovered := filepath.Join(managed, "Live", ".piclib-recovery", "drive", recoveredPlan.ID, path.Base(baseline.Path))
			body, err := os.ReadFile(recovered)
			liveCheck(t, "local recovery bytes", err)
			if hash(body) != baseline.Hash {
				t.Fatal("local recovery did not preserve original generated bytes")
			}
		}
		if audit.failed.Load() {
			t.Fatal("manifest was attempted before generated payload verification")
		}
		t.Log("Service/native/jobs local recovery gate PASS")
		return
	}
	editComment := func(text string) {
		current, err := store.Comment(ctx, comment.ID)
		liveCheck(t, "current native comment", err)
		comment, err = store.EditComment(ctx, current.ID, current.Revision, catalog.CommentInput{Source: text, Readable: text, Format: "plain", Author: "owner"}, "edit")
		liveCheck(t, "edit native generated comment", err)
	}
	editComment("Generated local metadata-only revision")
	beforeUploads := audit.count()
	run("local metadata-only publication", "keep-local", false, false)
	if audit.count() != beforeUploads {
		t.Fatal("metadata-only local edit uploaded payload bytes")
	}
	remoteEdit := func(edit func(*Manifest)) {
		liveAppend(t, ctx, actor, service, selection.ID, child.ID, edit)
	}
	remoteEdit(func(m *Manifest) {
		m.Items[0].Metadata.Comments[0].Source = "Generated remote metadata-only revision"
		m.Items[0].Metadata.Version.Title = "Generated remote edition title"
	})
	run("remote metadata-only native merge", "keep-remote", false, false)
	currentComment, err := store.Comment(ctx, comment.ID)
	liveCheck(t, "read merged native comment", err)
	if currentComment.Source != "Generated remote metadata-only revision" {
		t.Fatal("remote annotation did not enter the native comment catalog")
	}
	currentAlbums, err := store.Albums(ctx)
	liveCheck(t, "read merged native album identity", err)
	if len(currentAlbums) != 1 || currentAlbums[0].ID != album.ID {
		t.Fatal("metadata roundtrip duplicated the original native album")
	}

	incoming := liveJPEG(t, 37)
	remotePayload := liveUpload(t, ctx, actor, child.ID, "remote.jpg", incoming)
	remoteEdit(func(m *Manifest) {
		m.Items = append(m.Items, ManifestItem{Key: "zz-generated-remote", Path: "Live/remote.jpg", RemoteID: remotePayload.ID, SHA256: hash(incoming), Bytes: int64(len(incoming)),
			Metadata: Metadata{Comments: []SyncComment{{ID: uuid.NewString(), Source: "Generated incoming comment", Format: "plain", Author: "Generated remote owner"}}, Albums: []SyncAlbum{{ID: "generated-remote-album", Name: "Generated incoming album"}},
				Version: &SyncVersion{Photo: "1000", Version: "1001", Representation: "1002", Role: "original", Position: 1, Preferred: true, PreferredRepresentation: true, Title: "Generated incoming edition"}}})
	})
	run("remote generated addition through native EXIF and recoverable jobs", "keep-remote", false, false)
	files, err = store.DriveFiles(ctx, root.ID, "Live")
	liveCheck(t, "native incoming inventory", err)
	if len(files) != 2 || nativeInspections.Load() < 2 {
		t.Fatal("remote addition did not pass actual native inspection/publication")
	}
	for _, file := range files {
		b, err := os.ReadFile(filepath.Join(managed, file.Path))
		liveCheck(t, "native exact generated bytes", err)
		if hash(b) != hash(localBytes) && hash(b) != hash(incoming) {
			t.Fatal("native import changed generated original bytes")
		}
	}
	for _, choice := range []string{"keep-local", "keep-remote"} {
		editComment("Generated simultaneous local " + choice)
		remoteEdit(func(m *Manifest) {
			for i := range m.Items {
				for j := range m.Items[i].Metadata.Comments {
					if m.Items[i].Metadata.Comments[j].ID == comment.ID {
						m.Items[i].Metadata.Comments[j].Source = "Generated simultaneous remote " + choice
					}
				}
			}
		})
		p := livePreview(t, ctx, service, selection.ID)
		conflict := false
		for _, item := range p.Items {
			conflict = conflict || item.Classification == "conflict"
		}
		if !conflict {
			t.Fatal("simultaneous generated annotation edits did not produce a three-way conflict")
		}
		run("concurrent annotation explicit "+choice, choice, false, false)
	}
	currentSelection, err := service.selection(ctx, selection.ID)
	liveCheck(t, "concurrent generated payload baseline", err)
	var concurrent Baseline
	for _, b := range currentSelection.Baseline {
		if b.Photo == photo.ID {
			concurrent = b
		}
	}
	if concurrent.RemoteID == "" {
		t.Fatal("generated original mapping was lost")
	}
	localConcurrent, remoteConcurrent := liveJPEG(t, 79), liveJPEG(t, 91)
	liveCheck(t, "generated local concurrent payload edit", os.WriteFile(filepath.Join(managed, concurrent.Path), localConcurrent, 0600))
	competing := liveUpload(t, ctx, actor, child.ID, path.Base(concurrent.Path), remoteConcurrent)
	remoteEdit(func(m *Manifest) {
		for i := range m.Items {
			if m.Items[i].Key == concurrent.Key {
				m.Items[i].RemoteID, m.Items[i].SHA256, m.Items[i].Bytes = competing.ID, hash(remoteConcurrent), int64(len(remoteConcurrent))
			}
		}
	})
	run("concurrent generated payloads explicit keep-both with annotation identity copies", "keep-both", false, false)
	files, err = store.DriveFiles(ctx, root.ID, "Live")
	liveCheck(t, "native keep-both inventory", err)
	if len(files) != 3 {
		t.Fatal("keep-both did not preserve three distinct generated originals")
	}
	foundHashes := map[string]bool{}
	for _, file := range files {
		b, err := os.ReadFile(filepath.Join(managed, file.Path))
		liveCheck(t, "native keep-both exact bytes", err)
		foundHashes[hash(b)] = true
	}
	if !foundHashes[hash(localConcurrent)] || !foundHashes[hash(remoteConcurrent)] || !foundHashes[hash(incoming)] {
		t.Fatal("keep-both rewrote or lost a generated original")
	}

	// Fault only after a real remote manifest was uploaded and hash-verified.
	// A new Service and scheduler must consume the durable stable-ID journal.
	editComment("Generated restart boundary")
	var interrupt atomic.Bool
	interrupt.Store(true)
	service.cfg.Fault = func(point string) error {
		if point == "manifest_published" && interrupt.CompareAndSwap(true, false) {
			return errors.New("generated Service live interruption")
		}
		return nil
	}
	p := livePreview(t, ctx, service, selection.ID)
	in := ApplyRequest{ID: p.ID, Snapshot: p.Snapshot, Confirmed: true}
	for _, item := range p.Items {
		choice := "keep-local"
		if item.Classification == "in_sync" {
			choice = "verify"
		}
		in.Decisions = append(in.Decisions, Decision{item.Key, choice})
	}
	_, err = service.Apply(ctx, in)
	liveCheck(t, "interrupted run explicit approval", err)
	scheduler.Notify()
	liveWait(t, ctx, "durable injected interruption", func() (bool, error) {
		current, err := service.plan(ctx, p.ID)
		if err != nil {
			return false, err
		}
		job, err := store.Job(ctx, current.JobID)
		return !interrupt.Load() && job.State == "failed", err
	})
	beforeRestart, err := actor.ListAll(ctx, child.ID)
	liveCheck(t, "generated inventory before restart", err)
	liveCheck(t, "stop actual scheduler", scheduler.Close())
	liveCheck(t, "close actual Service", service.Close())
	service, err = New(cfg)
	liveCheck(t, "restart actual Service", err)
	_, _, err = service.client(ctx)
	liveCheck(t, "restore protected actual Service grant", err)
	audit.Client = service.provider.(*driveprovider.Client)
	service.provider = audit
	startJobs()
	_, err = service.Retry(ctx, p.ID)
	liveCheck(t, "explicit durable retry", err)
	scheduler.Notify()
	liveComplete(t, ctx, service, scheduler, p.ID)
	afterRestart, err := actor.ListAll(ctx, child.ID)
	liveCheck(t, "generated inventory after restart", err)
	if !liveSameIDs(beforeRestart, afterRestart) {
		t.Fatal("interrupted publication retry created duplicate remote IDs")
	}
	t.Log("interrupted real manifest publication, protected restart, stable IDs: PASS")

	sel, err := service.selection(ctx, selection.ID)
	liveCheck(t, "verified mappings", err)
	var selected []Baseline
	for _, b := range sel.Baseline {
		if !b.Tombstone {
			selected = append(selected, b)
		}
	}
	if len(selected) != 3 {
		t.Fatal("expected exactly three generated mapped originals")
	}
	renamed, _, err := liveRead(ctx, actor, selected[0].RemoteID)
	liveCheck(t, "fresh conditional rename snapshot", err)
	_, err = actor.Rename(ctx, renamed.ID, renamed.ETag, "remote-renamed.jpg", uuid.NewString())
	liveCheck(t, "generated remote actor conditional rename", err)
	run("reviewed remote rename to recoverable local rename", "rename-local", false, true)
	sel, err = service.selection(ctx, selection.ID)
	liveCheck(t, "fresh post-rename selection authority", err)
	account, _, err := service.loadAccount(ctx)
	liveCheck(t, "fresh post-restart account authority", err)
	files, err = store.DriveFiles(ctx, root.ID, "Live")
	liveCheck(t, "native renamed identity", err)
	for _, file := range files {
		if file.ID != selected[0].File {
			continue
		}
		destination := "Live/local-renamed.jpg"
		sig, err := root.Source.RecoverRename(ctx, file.Path, destination, file.Signature, selected[0].Hash, func() error { return service.permit(ctx, sel, account.Epoch) })
		liveCheck(t, "generated native local actor rename", err)
		liveCheck(t, "catalog generated local actor rename", store.CommitDriveMove(ctx, root.ID, root.Revision, file.ID, file.Revision, file.Path, destination, selected[0].Hash, sig, false))
	}
	run("reviewed local rename to native-v2 conditional remote rename", "rename-remote", false, true)
	sel, err = service.selection(ctx, selection.ID)
	liveCheck(t, "post-rename mappings", err)
	for _, b := range sel.Baseline {
		if b.File == selected[0].File {
			selected[0] = b
		}
	}
	liveCheck(t, "remove generated local fixture only", os.Remove(filepath.Join(managed, selected[0].Path)))
	run("reviewed local absence to native-v2 conditional remote trash", "trash-remote", true, false)
	trashed, err := actor.Get(ctx, selected[0].RemoteID)
	liveCheck(t, "verify actual conditional trash", err)
	if !trashed.Trashed {
		t.Fatal("reviewed remote deletion was not remote trash")
	}
	if audit.failed.Load() {
		t.Fatal("manifest was attempted before generated payload verification")
	}
	t.Log("Service/native/jobs live gate PASS; OAuth restoration fixture is distinct from callback acceptance; generated child retained for inspection")
}

func liveCheck(t *testing.T, step string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", step, err)
	}
}

func liveWait(t *testing.T, ctx context.Context, step string, ready func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		ok, err := ready()
		liveCheck(t, step, err)
		if ok {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s: context ended", step)
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatalf("%s: bounded wait expired", step)
}

func liveComplete(t *testing.T, ctx context.Context, service *Service, scheduler *jobs.Engine, id string) {
	t.Helper()
	liveWait(t, ctx, "real sync/native job completion", func() (bool, error) {
		p, err := service.plan(ctx, id)
		if err != nil || p.State == "verified" {
			return p.State == "verified", err
		}
		if p.State == "awaiting_import" {
			allComplete := true
			for _, checkpoint := range p.Progress {
				if checkpoint.OperationID != "" {
					op, err := service.cfg.Store.Operation(ctx, checkpoint.OperationID)
					if err != nil {
						return false, err
					}
					allComplete = allComplete && op.State == "completed"
				}
			}
			job, err := service.cfg.Store.Job(ctx, p.JobID)
			if err != nil {
				return false, err
			}
			if allComplete && job.State == "completed" {
				_, err = service.Retry(ctx, id)
				if err != nil && !errors.Is(err, catalog.ErrBusy) {
					return false, err
				}
				scheduler.Notify()
			}
		} else if p.State == "needs_review" || p.State == "authorization_expired" || p.State == "quota" || p.State == "offline" {
			return false, errors.New("real Service stopped at durable state " + p.State)
		}
		return false, nil
	})
}

func livePreview(t *testing.T, ctx context.Context, service *Service, selection string) Plan {
	t.Helper()
	// This retries only read-only preview after our generated fixture mutations;
	// it never relaxes a reviewed plan, provider validator, or applied snapshot.
	for range 6 {
		p, err := service.Preview(ctx, selection)
		if err == nil {
			return p
		}
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.Conflict {
			liveCheck(t, "real Service preview", err)
		}
		time.Sleep(time.Second)
	}
	t.Fatal("generated fixture did not settle for exact Service preview")
	return Plan{}
}

func liveRead(ctx context.Context, client *driveprovider.Client, id string) (driveprovider.File, []byte, error) {
	for range 6 {
		f, err := client.Get(ctx, id)
		if err != nil {
			return f, nil, err
		}
		b, verified, err := client.DownloadRevision(ctx, f, MaxFileBytes)
		if err == nil {
			return verified, b, nil
		}
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.Conflict {
			return f, nil, err
		}
		time.Sleep(time.Second)
	}
	return driveprovider.File{}, nil, errors.New("generated fixture exact revision did not settle")
}

func liveUpload(t *testing.T, ctx context.Context, client *driveprovider.Client, folder, name string, b []byte) driveprovider.File {
	t.Helper()
	id, err := client.GenerateID(ctx)
	liveCheck(t, "generated remote actor stable ID", err)
	_, err = client.Upload(ctx, driveprovider.UploadRequest{ID: id, ParentID: folder, Name: name, MIMEType: uploadMIME(name), Intent: uuid.NewString(), Content: b})
	liveCheck(t, "generated remote actor upload", err)
	verified, got, err := liveRead(ctx, client, id)
	liveCheck(t, "generated remote actor immutable verification", err)
	if hash(got) != hash(b) {
		t.Fatal("generated remote actor readback hash mismatch")
	}
	return verified
}

func liveAppend(t *testing.T, ctx context.Context, client *driveprovider.Client, service *Service, selection, folder string, edit func(*Manifest)) {
	t.Helper()
	files, err := remoteInventory(ctx, client, folder, nil)
	liveCheck(t, "generated remote actor complete inventory", err)
	info, err := service.cfg.Store.Info(ctx)
	liveCheck(t, "native namespace", err)
	log, err := readManifestLog(ctx, client, files, info.UUID, selection, map[string]*manifestNode{})
	liveCheck(t, "generated remote actor chain", err)
	if log.tip == nil {
		t.Fatal("generated remote actor requires an existing verified manifest")
	}
	m := *log.tip.manifest
	m.Version, m.Generation, m.ParentID, m.ParentHash = 2, m.Generation+1, log.tip.file.ID, log.tip.hash
	edit(&m)
	b, err := json.Marshal(m)
	liveCheck(t, "generated portable metadata document", err)
	liveUpload(t, ctx, client, folder, manifestName(m.Generation, uuid.NewString()), b)
}

func liveJPEG(t *testing.T, seed uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := range 24 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{R: uint8(x*7) + seed, G: uint8(y*9) + seed, B: seed, A: 255})
		}

	}
	var b bytes.Buffer
	liveCheck(t, "generate JPEG fixture", jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}))
	// A generated TIFF Make entry ensures the real go-exif reader, not only
	// image.DecodeConfig, is exercised without borrowing anyone's photograph.
	makeValue := []byte("Piclib generated\x00")
	tiff := make([]byte, 26+len(makeValue))
	copy(tiff, []byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	binary.LittleEndian.PutUint16(tiff[8:10], 1)
	binary.LittleEndian.PutUint16(tiff[10:12], 0x010f)
	binary.LittleEndian.PutUint16(tiff[12:14], 2)
	binary.LittleEndian.PutUint32(tiff[14:18], uint32(len(makeValue)))
	binary.LittleEndian.PutUint32(tiff[18:22], 26)
	copy(tiff[26:], makeValue)
	app := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1, byte((len(app) + 2) >> 8), byte(len(app) + 2)}
	out = append(out, app...)
	return append(out, b.Bytes()[2:]...)
}

func TestLiveGeneratedJPEGNativeFixture(t *testing.T) {
	tools, err := imaging.New()
	liveCheck(t, "native generated fixture tools", err)
	name := filepath.Join(t.TempDir(), "generated.jpg")
	liveCheck(t, "write generated EXIF JPEG", os.WriteFile(name, liveJPEG(t, 11), 0600))
	file, err := os.Open(name)
	liveCheck(t, "open generated EXIF JPEG", err)
	defer file.Close()
	info, err := tools.ReadFileInfo(context.Background(), file)
	liveCheck(t, "real generated EXIF inspection", err)
	if info.MetadataError != "" || !info.Metadata.Present || len(info.Metadata.Tags) == 0 || info.Width != 32 || info.Height != 24 {
		t.Fatal("generated fixture did not provide real native EXIF and image dimensions")
	}
	format, err := canonicalPayloadFormat(info.Format)
	liveCheck(t, "canonical native JPEG format", err)
	raw, err := json.Marshal(info.Metadata)
	liveCheck(t, "native generated metadata", err)
	f := fixture(t, false)
	_, err = f.store.ReserveImport(f.ctx, f.root.ID, "Generated real native JPEG", catalog.Extraction{Format: format, Width: info.Width, Height: info.Height, Metadata: raw}, nil)
	liveCheck(t, "actual catalog ReserveImport with canonical native generated JPEG", err)
}

func TestLiveGeneratedRasterNativeFixtures(t *testing.T) {
	for _, expected := range []string{"png", "tiff"} {
		t.Run(expected, func(t *testing.T) {
			tools, err := imaging.New()
			liveCheck(t, "real native raster tools", err)
			name := filepath.Join(t.TempDir(), "generated."+expected)
			liveCheck(t, "write generated raster", os.WriteFile(name, generatedRaster(t, expected), 0600))
			file, err := os.Open(name)
			liveCheck(t, "open generated raster", err)
			defer file.Close()
			info, err := tools.ReadFileInfo(context.Background(), file)
			liveCheck(t, "real native raster inspection", err)
			if info.MetadataError != "" || info.Width != 20 || info.Height != 10 {
				t.Fatal("real native raster inspection did not validate generated dimensions and metadata")
			}
			format, err := canonicalPayloadFormat(info.Format)
			liveCheck(t, "canonical native raster format", err)
			if format != expected {
				t.Fatal("native raster format mismatch")
			}
			raw, err := json.Marshal(info.Metadata)
			liveCheck(t, "native raster metadata", err)
			f := fixture(t, false)
			_, err = f.store.ReserveImport(f.ctx, f.root.ID, "Generated native raster", catalog.Extraction{Format: format, Width: info.Width, Height: info.Height, Metadata: raw}, nil)
			liveCheck(t, "actual native raster catalog reservation", err)
		})
	}
}

type livePublicationAudit struct {
	*driveprovider.Client
	t       *testing.T
	mu      sync.Mutex
	uploads map[string]bool
	failed  atomic.Bool
}

func (a *livePublicationAudit) Upload(ctx context.Context, in driveprovider.UploadRequest) (driveprovider.File, error) {
	a.mu.Lock()
	if isManifest(in.Name) {
		for _, verified := range a.uploads {
			if !verified {
				a.failed.Store(true)
				a.mu.Unlock()
				return driveprovider.File{}, errors.New("manifest attempted before payload verification")
			}
		}
	} else {
		a.uploads[in.ID] = false
	}
	a.mu.Unlock()
	f, err := a.Client.Upload(ctx, in)
	a.diagnostic(err)
	return f, err
}

func (a *livePublicationAudit) DownloadRevision(ctx context.Context, expected driveprovider.File, max int64) ([]byte, driveprovider.File, error) {
	b, f, err := a.Client.DownloadRevision(ctx, expected, max)
	a.diagnostic(err)
	if err == nil {
		a.mu.Lock()
		if _, ok := a.uploads[f.ID]; ok {
			a.uploads[f.ID] = true
		}
		a.mu.Unlock()
	}
	return b, f, err
}

func (a *livePublicationAudit) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.uploads)
}

func (a *livePublicationAudit) diagnostic(err error) {
	var pe *driveprovider.Error
	if !errors.As(err, &pe) {
		return
	}
	op := pe.Operation
	if len(op) > 160 {
		op = "redacted"
	}
	for _, c := range op {
		if c < 'a' || c > 'z' {
			if c < '0' || c > '9' {
				if c != '-' && c != '_' && c != '/' {
					op = "redacted"
					break
				}
			}
		}
	}
	a.t.Logf("sanitized provider diagnostic: kind=%s status=%d operation=%s", pe.Kind, pe.Status, op)
}

func liveSameIDs(a, b []driveprovider.File) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]bool{}
	for _, f := range a {
		set[f.ID] = true
	}
	for _, f := range b {
		if !set[f.ID] {
			return false
		}
	}
	return true
}

func liveCachedSecret(t *testing.T, name, approved string) (json.RawMessage, time.Time) {
	t.Helper()
	fail := func() {
		t.Fatal("protected live grant unavailable, expired, wrong generated root, or insecure; no OAuth attempted")
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		fail()
	}
	parent := filepath.Dir(abs)
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil || canonical != parent {
		fail()
	}
	owned := func(info os.FileInfo) bool {
		stat, ok := info.Sys().(*syscall.Stat_t)
		return ok && stat.Uid == uint32(os.Geteuid())
	}
	dir, err := os.Lstat(parent)
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || !owned(dir) {
		fail()
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !owned(info) || info.Size() > 128<<10 {
		fail()
	}
	file, err := os.Open(abs)
	if err != nil {
		fail()
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		fail()
	}
	b, err := io.ReadAll(io.LimitReader(file, 128<<10+1))
	if err != nil || len(b) > 128<<10 {
		fail()
	}
	var record struct {
		Version int             `json:"version"`
		Expires int64           `json:"expires"`
		Folder  string          `json:"generated_folder"`
		Secret  json.RawMessage `json:"secret"`
	}
	if json.Unmarshal(b, &record) != nil || record.Version != 1 || record.Folder != approved || record.Expires <= time.Now().Unix() || record.Expires > time.Now().Add(2*time.Hour).Unix() {
		fail()
	}
	return record.Secret, time.Unix(record.Expires, 0)
}
