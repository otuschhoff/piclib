package drivesync

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/organize"
	"github.com/otuschhoff/piclib/internal/source"
)

func sourcePath(name string) error {
	if len(name) > 1023 {
		return ErrUnsupported
	}
	if err := source.Relative(name); err != nil {
		return err
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrUnsupported
		}
	}
	for _, part := range strings.Split(strings.ToLower(name), "/") {
		if strings.TrimRight(part, ". ") != part || strings.ContainsAny(part, `<>:"|?*`) {
			return ErrUnsupported
		}
		if strings.HasPrefix(part, ".piclib") || part == "catalog.sqlite" || strings.HasSuffix(part, "-wal") || strings.HasSuffix(part, "-shm") || part == "staging" || part == "recovery" || part == "cache" {
			return ErrUnsupported
		}
	}
	return nil
}

func payloadName(name string) bool {
	if isObfuscatedName(path.Base(name)) {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".orf", ".png", ".tif", ".tiff", ".xmp":
		return true
	}
	return false
}

func (s *Service) permit(ctx context.Context, selection Selection, epoch int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a, _, err := s.loadAccount(ctx)
	if err != nil {
		return err
	}
	if !a.Connected || a.ID != selection.Account || a.Epoch != epoch {
		return ErrDisconnected
	}
	current, err := s.selection(ctx, selection.ID)
	if err != nil {
		return err
	}
	if !current.Enabled || current.revision != selection.revision {
		return ErrReview
	}
	return s.cfg.Store.CheckDriveAuthority(ctx, selection.RootID, selection.RootRevision)
}

func (s *Service) metadata(ctx context.Context, selection Selection, f catalog.PlanningFile) (Metadata, error) {
	return s.metadataWithIdentities(ctx, selection, f, nil)
}

func (s *Service) metadataWithIdentities(ctx context.Context, selection Selection, f catalog.PlanningFile, identities map[string]string) (Metadata, error) {
	resolveID := func(kind, local string) (string, error) {
		if identities != nil {
			if remote, ok := identities[kind+"\x00"+local]; ok {
				return remote, nil
			}
			return local, nil
		}
		return s.cfg.Store.DriveMetadataIdentity(ctx, selection.ID, kind, local)
	}
	out := Metadata{}
	if selection.Tags {
		tags := []SyncTag{}
		cursor := ""
		for {
			page, err := s.cfg.Store.TagSelection(ctx, []catalog.ID{f.Photo}, cursor, 100)
			if err != nil {
				return out, err
			}
			for _, tag := range page.Tags {
				id, err := resolveID("tag", string(tag.ID))
				if err != nil {
					return out, err
				}
				tags = append(tags, SyncTag{id, tag.Label})
			}
			cursor = page.NextCursor
			if cursor == "" {
				break
			}
		}
		out.Tags = &tags
	}
	if selection.Comments {
		comments, err := s.cfg.Store.Comments(ctx, f.Photo)
		if err != nil {
			return out, err
		}
		for _, c := range comments {
			if c.Version != nil && *c.Version != f.Version {
				continue
			}
			out.Comments = append(out.Comments, SyncComment{ID: c.ID, Source: c.Source, Format: c.Format, Author: c.Author, Deleted: c.Deleted, VersionScoped: c.Version != nil})
		}
	}
	if selection.Albums {
		albums, err := s.cfg.Store.PhotoAlbums(ctx, f.Photo)
		if err != nil {
			return out, err
		}
		for _, a := range albums {
			out.Albums = append(out.Albums, SyncAlbum{string(a.ID), a.Name, a.Description})
		}
	}
	if selection.Relationships {
		versions, err := s.cfg.Store.Versions(ctx, f.Photo)
		if err != nil {
			return out, err
		}
		for _, v := range versions.Editions {
			if v.ID == f.Version {
				rep, err := s.cfg.Store.Representation(ctx, f.Representation)
				if err != nil {
					return out, err
				}
				out.Version = &SyncVersion{Photo: string(f.Photo), Version: string(f.Version), Title: v.Title, Preferred: versions.Photo.PreferredVersion != nil && *versions.Photo.PreferredVersion == v.ID, Representation: string(f.Representation), Role: rep.Role, Position: v.Position, PreferredRepresentation: v.PreferredRepresentation != nil && *v.PreferredRepresentation == f.Representation}
			}
		}
	}
	if selection.People {
		faces, err := s.cfg.Store.Faces(ctx, f.Photo)
		if err != nil {
			return out, err
		}
		for _, face := range faces {
			if face.Representation != f.Representation {
				continue
			}
			region, err := json.Marshal(face.Region)
			if err != nil {
				return out, err
			}
			if face.Deleted {
				continue
			}
			name := ""
			if face.Person != "" {
				person, err := s.cfg.Store.DrivePerson(ctx, face.Person)
				if err != nil {
					return out, err
				}
				name = person.Name
			}
			out.People = append(out.People, SyncFace{ID: face.ID, Person: face.Person, Name: name, State: face.State, Region: region})
		}
	}
	// Re-export the portable IDs received from another catalog, not this
	// catalog's numeric album IDs or locally allocated annotation UUIDs.
	for j := range out.Comments {
		id, err := resolveID("comment", out.Comments[j].ID)
		if err != nil {
			return out, err
		}
		out.Comments[j].ID = id
	}
	for j := range out.Albums {
		id, err := resolveID("album", out.Albums[j].ID)
		if err != nil {
			return out, err
		}
		out.Albums[j].ID = id
	}
	for j := range out.People {
		id, err := resolveID("face", out.People[j].ID)
		if err != nil {
			return out, err
		}
		out.People[j].ID = id
		if out.People[j].Person != "" {
			person, err := resolveID("person", out.People[j].Person)
			if err != nil {
				return out, err
			}
			out.People[j].Person = person
		}
	}
	if out.Version != nil {
		for _, entity := range []struct {
			kind string
			id   *string
		}{
			{"photo", &out.Version.Photo},
			{"version", &out.Version.Version},
			{"representation", &out.Version.Representation},
		} {
			if *entity.id == "" {
				continue
			}
			id, err := resolveID(entity.kind, *entity.id)
			if err != nil {
				return out, err
			}
			*entity.id = id
		}
	}
	if err := validateMetadata(out); err != nil {
		return out, err
	}
	return out, nil
}

// Classify compares content and opted-in metadata independently against common
// evidence. Missing is not a tombstone; a first sync never infers deletion.
func Classify(local, remote, base *Baseline) string {
	if local == nil && remote == nil {
		if base != nil && base.Tombstone {
			return "tombstone_verified"
		}
		return "missing_both"
	}
	if base == nil {
		if local == nil {
			return "remote_added"
		}
		if remote == nil {
			return "local_added"
		}
		if local.Hash == remote.Hash && local.MetadataHash == remote.MetadataHash && isObfuscatedName(local.RemoteName) == isObfuscatedName(remote.RemoteName) {
			return "in_sync"
		}
		return "conflict"
	}
	if local == nil {
		return "local_missing"
	}
	if remote == nil {
		return "remote_missing"
	}
	obfChanged := local.RemoteName != "" && remote.RemoteName != "" && isObfuscatedName(local.RemoteName) != isObfuscatedName(remote.RemoteName)
	lc := local.Hash != base.Hash || local.MetadataHash != base.MetadataHash || obfChanged
	rc := remote.Hash != base.Hash || remote.MetadataHash != base.MetadataHash
	if local.Hash == remote.Hash && local.MetadataHash == remote.MetadataHash && !obfChanged {
		if local.Path != base.Path {
			return "local_renamed"
		}
		if remote.RemoteName != base.RemoteName {
			return "remote_renamed"
		}
		return "in_sync"
	}
	if lc && rc {
		return "conflict"
	}
	if lc {
		return "local_changed"
	}
	if rc {
		return "remote_changed"
	}
	return "conflict"
}

func choices(class string) []string {
	switch class {
	case "in_sync", "tombstone_verified":
		return []string{"verify"}
	case "local_added", "local_changed":
		return []string{"keep-local", "keep-both", "skip"}
	case "remote_added", "remote_changed":
		return []string{"keep-remote", "keep-both", "skip"}
	case "local_missing":
		return []string{"keep-remote", "trash-remote", "skip"}
	case "remote_missing":
		return []string{"keep-local", "recover-local", "skip"}
	case "local_renamed":
		return []string{"rename-remote", "keep-both", "skip"}
	case "remote_renamed":
		return []string{"rename-local", "keep-both", "skip"}
	case "remote_duplicate":
		return []string{"trash-remote", "skip"}
	case "missing_both":
		return []string{"skip"}
	default:
		return []string{"keep-local", "keep-remote", "keep-both", "skip"}
	}
}

func decodeManifest(data []byte, namespace, selection string) (*Manifest, error) {
	if len(data) > MaxManifestBytes {
		return nil, ErrUnsupported
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var m Manifest
	if err := d.Decode(&m); err != nil {
		return nil, ErrReview
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, ErrReview
	}
	if (m.Version != 1 && m.Version != 2) || m.Namespace != namespace || m.SelectionID != selection || m.Generation < 1 || len(m.Items) > MaxFiles {
		return nil, ErrReview
	}
	if m.Version == 1 && (m.ParentID != "" || m.ParentHash != "") {
		return nil, ErrReview
	}
	if m.Version == 2 {
		if m.Generation == 1 && (m.ParentID != "" || m.ParentHash != "") {
			return nil, ErrReview
		}
		if m.Generation > 1 && (m.ParentID == "" || len(m.ParentID) > 256) {
			return nil, ErrReview
		}
		if m.ParentID != "" {
			if _, err := hexHash(m.ParentHash); err != nil {
				return nil, ErrReview
			}
		}
	}
	keys, ids, paths := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, i := range m.Items {
		if i.Key == "" || len(i.Key) > 128 || i.RemoteID == "" || len(i.RemoteID) > 256 || len(i.SHA256) != 64 || i.Bytes < 1 || i.Bytes > MaxFileBytes || sourcePath(i.Path) != nil || !payloadName(i.Path) {
			return nil, ErrReview
		}
		if _, err := hexHash(i.SHA256); err != nil {
			return nil, ErrReview
		}
		if keys[i.Key] || ids[i.RemoteID] || paths[organize.CollisionKey(i.Path)] {
			return nil, ErrReview
		}
		keys[i.Key] = true
		ids[i.RemoteID] = true
		paths[organize.CollisionKey(i.Path)] = true
		if err := validateMetadata(i.Metadata); err != nil {
			return nil, err
		}
	}
	return &m, nil
}

func hexHash(s string) ([]byte, error) {
	if len(s) != 64 || strings.ToLower(s) != s {
		return nil, ErrReview
	}
	return hex.DecodeString(s)
}

func (s *Service) Preview(ctx context.Context, id string) (Plan, error) {
	return s.preview(ctx, id, true)
}

func (s *Service) preview(ctx context.Context, id string, persist bool) (Plan, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	release, err := s.acquireWorkOrBusy(ctx, 2*time.Second)
	if err != nil {
		return Plan{}, err
	}
	defer release()
	if err := s.owner(ctx); err != nil {
		return Plan{}, err
	}
	sel, err := s.selection(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	provider, a, err := s.client(ctx)
	if err != nil {
		return Plan{}, err
	}
	if err := s.permit(ctx, sel, a.Epoch); err != nil {
		return Plan{}, err
	}
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return Plan{}, err
	}
	if err := root.Source.Available(); err != nil {
		return Plan{}, err
	}
	files, err := s.cfg.Store.DriveFiles(ctx, sel.RootID, sel.Subpath)
	if err != nil {
		return Plan{}, err
	}
	identities, err := s.cfg.Store.DriveMetadataIdentities(ctx, sel.ID)
	if err != nil {
		return Plan{}, err
	}
	supersededSet := make(map[catalog.ID]bool, len(sel.Superseded))
	for _, sid := range sel.Superseded {
		supersededSet[sid] = true
	}
	baselineByFile := make(map[catalog.ID]string, len(sel.Baseline))
	baselineByRemoteID := make(map[string]string, len(sel.Baseline))
	for k, b := range sel.Baseline {
		if b.File != "" && !strings.HasSuffix(k, ":sidecar") {
			baselineByFile[b.File] = k
		}
		if b.RemoteID != "" {
			baselineByRemoteID[b.RemoteID] = k
		}
	}
	// Cache whether each parent directory contains any .xmp/.aae/.thm sidecar
	// so PlanSidecars does not re-scan every month directory once per photo.
	dirHasSidecar := map[string]bool{}
	var rootFS *os.Root
	if opened, openErr := os.OpenRoot(root.Source.Path); openErr == nil {
		rootFS = opened
		defer rootFS.Close()
	}
	parentMayHaveSidecar := func(relFile string) bool {
		parent := path.Dir(relFile)
		if has, ok := dirHasSidecar[parent]; ok {
			return has
		}
		if rootFS == nil {
			dirHasSidecar[parent] = true
			return true
		}
		d, openErr := rootFS.Open(parent)
		if openErr != nil {
			dirHasSidecar[parent] = true
			return true
		}
		names, readErr := d.Readdirnames(-1)
		_ = d.Close()
		if readErr != nil {
			dirHasSidecar[parent] = true
			return true
		}
		has := false
		for _, entry := range names {
			ext := strings.ToLower(path.Ext(entry))
			if ext == ".xmp" || ext == ".aae" || ext == ".thm" {
				has = true
				break
			}
		}
		dirHasSidecar[parent] = has
		return has
	}
	local := map[string]*catalog.PlanningFile{}
	meta := map[string]Metadata{}
	var total int64
	for _, original := range files {
		f := original
		if supersededSet[f.ID] {
			continue
		}
		if !payloadName(f.Path) || sourcePath(f.Path) != nil {
			return Plan{}, ErrUnsupported
		}
		sig, err := root.Source.Inspect(f.Path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if err := root.Source.Available(); err != nil {
					return Plan{}, err
				}
				continue
			}
			return Plan{}, err
		}
		maxPlain := MaxFileBytes
		if f.Private {
			maxPlain -= obfuscatedHeaderBytes
		}
		if sig.Size < 1 || sig.Size > maxPlain {
			return Plan{}, ErrUnsupported
		}
		total += sig.Size
		if total > MaxRunBytes {
			return Plan{}, ErrUnsupported
		}
		// Reuse the verified scan hash during Preview when the live file signature
		// still matches the catalog observation; apply re-verifies bytes on upload.
		if len(f.SHA256) != 64 || !source.Matches(sig, f.Signature) {
			check, err := (&source.Verifier{}).Verify(ctx, root.Source, f.Path, sig, nil)
			if err != nil {
				return Plan{}, err
			}
			f.SHA256 = check.SHA256
		}
		f.Signature = sig
		key := "file:" + string(f.ID)
		if existingKey, ok := baselineByFile[f.ID]; ok {
			key = existingKey
		}
		local[key] = &f
		m, err := s.metadataWithIdentities(ctx, sel, f, identities)
		if err != nil {
			return Plan{}, err
		}
		meta[key] = m
		var sidecar *source.PlannedSidecar
		if parentMayHaveSidecar(f.Path) {
			var issues []string
			sidecar, issues, err = root.Source.PlanSidecars(ctx, f.Path)
			if err != nil {
				return Plan{}, err
			}
			if len(issues) > 0 {
				return Plan{}, ErrReview
			}
		}
		if sidecar != nil {
			if sidecar.Signature.Size > MaxFileBytes {
				return Plan{}, ErrUnsupported
			}
			check, err := (&source.Verifier{}).Verify(ctx, root.Source, sidecar.Path, sidecar.Signature, nil)
			if err != nil {
				return Plan{}, err
			}
			side := f
			side.Path = sidecar.Path
			side.Signature = sidecar.Signature
			side.SHA256 = check.SHA256
			side.Format = "xmp"
			local[key+":sidecar"] = &side
			meta[key+":sidecar"] = Metadata{}
			total += side.Signature.Size
		}
	}
	if len(local) > MaxFiles || total > MaxRunBytes {
		return Plan{}, ErrUnsupported
	}
	inventory, folderTree, err := walkRemoteTree(ctx, provider, sel.FolderID, nil)
	if err != nil {
		return Plan{}, err
	}
	if len(inventory) > MaxRemoteObjects {
		return Plan{}, ErrUnsupported
	}
	info, err := s.cfg.Store.Info(ctx)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{ID: uuid.NewString(), SelectionID: sel.ID, State: "awaiting_review", Items: []Item{}, Warnings: []string{"Every changed item needs an explicit decision. Originals may contain all metadata.", "Local replacement imports a new version; existing bytes are retained. Rename/deletion require separate approval."}, Epoch: a.Epoch, SelectionRevision: sel.revision, Progress: map[string]Progress{}}
	actor, _ := catalog.ContextAuthority(ctx)
	p.Actor = actor.Principal
	p.Actor.Hash = ""
	p.CatalogRevision, err = s.cfg.Store.CatalogRevision(ctx)
	if err != nil {
		return Plan{}, err
	}
	remote := map[string]*driveprovider.File{}
	remoteHash := map[string]string{}
	remoteMetadata := map[string]Metadata{}
	remotePath := map[string]string{}
	redundantRemoteDups := 0
	for i := range inventory {
		f := inventory[i]
		if f.Trashed || f.DriveID != "" || !f.OwnedByMe || len(f.Parents) != 1 || !folderTree.hasID(f.Parents[0]) {
			return Plan{}, ErrReview
		}
		if strings.HasPrefix(f.MIMEType, "application/vnd.google-apps.") {
			return Plan{}, ErrUnsupported
		}
		if isManifest(f.Name) || isCatalogBackup(f.Name) {
			continue
		}
		if !payloadMIME(f.MIMEType) || !payloadName(f.Name) || path.Base(f.Name) != f.Name || sourcePath(f.Name) != nil || f.Size < 1 || f.Size > MaxFileBytes {
			return Plan{}, ErrUnsupported
		}
	}
	log, err := readManifestLog(ctx, provider, inventory, info.UUID, sel.ID, map[string]*manifestNode{})
	if err != nil {
		return Plan{}, err
	}
	if sel.ManifestID != "" && !log.manifests[sel.ManifestID] {
		return Plan{}, ErrReview
	}
	if log.tip != nil {
		p.Manifest = log.tip.manifest
		p.ManifestID = log.tip.file.ID
		p.ManifestETag = log.tip.file.ETag
		p.ManifestHash = log.tip.hash
	}
	manifestItems := map[string]ManifestItem{}
	if p.Manifest != nil {
		for _, i := range p.Manifest.Items {
			manifestItems[i.RemoteID] = i
		}
	}
	keys := map[string]bool{}
	for k := range local {
		keys[k] = true
	}
	for k := range sel.Baseline {
		keys[k] = true
	}
	if p.Manifest != nil {
		for _, entry := range p.Manifest.Items {
			keys[entry.Key] = true
			remotePath[entry.Key] = entry.Path
			remoteMetadata[entry.Key] = entry.Metadata
			if err := metadataConsent(sel, entry.Metadata); err != nil {
				return Plan{}, err
			}
		}
	}
	localByNameHash := make(map[string][]string, len(local))
	for lk, lf := range local {
		expectedName := path.Base(lf.Path)
		if lf.Private {
			expectedName = obfuscatedPayloadName(lk)
		}
		nhKey := expectedName + "\x00" + lf.SHA256
		localByNameHash[nhKey] = append(localByNameHash[nhKey], lk)
	}
	for nhKey := range localByNameHash {
		sort.Strings(localByNameHash[nhKey])
	}
	var remoteBytes int64
	for i := range inventory {
		f := inventory[i]
		if log.manifests[f.ID] || isCatalogBackup(f.Name) {
			continue
		}
		if _, current := manifestItems[f.ID]; !current && log.historical[f.ID] {
			continue
		}
		remoteBytes += f.Size
		if remoteBytes > MaxRunBytes {
			return Plan{}, ErrUnsupported
		}
		key := "remote:" + f.ID
		item, known := manifestItems[f.ID]
		if known {
			key = item.Key
			remotePath[key] = item.Path
			remoteMetadata[key] = item.Metadata
			if err := metadataConsent(sel, item.Metadata); err != nil {
				return Plan{}, err
			}
		}
		if k, ok := baselineByRemoteID[f.ID]; ok {
			if known && key != k {
				return Plan{}, ErrReview
			}
			key = k
			if !known {
				remotePath[key] = sel.Baseline[k].Path
			}
		}
		if _, exists := remote[key]; exists {
			return Plan{}, ErrReview
		}
		if remotePath[key] == "" {
			parentRel := ""
			if len(f.Parents) == 1 {
				parentRel = folderTree.pathFor(f.Parents[0])
			}
			remotePath[key] = path.Join(sel.Subpath, parentRel, f.Name)
		}
		if !within(sel.Subpath, remotePath[key]) {
			return Plan{}, ErrReview
		}
		var plainHash string
		switch {
		case !isObfuscatedName(f.Name) && len(f.SHA256Checksum) == 64:
			// Use Google Drive's server-computed SHA-256 directly during Preview
			// instead of downloading gigabytes of already-uploaded files.
			plainHash = strings.ToLower(f.SHA256Checksum)
		case isObfuscatedName(f.Name) && known && f.Size == item.Bytes+obfuscatedHeaderBytes:
			plainHash = item.SHA256
		default:
			data, verified, err := downloadRemote(ctx, provider, f, MaxFileBytes)
			if err != nil {
				return Plan{}, err
			}
			if !sameListedRemote(f, verified) || int64(len(data)) != f.Size {
				return Plan{}, fmt.Errorf("preview-remote-verify (%s): %w", f.Name, ErrReview)
			}
			plain, isObf, err := deobfuscateBytes(data)
			if err != nil || (isObfuscatedName(f.Name) && !isObf) {
				return Plan{}, ErrReview
			}
			plainHash = hash(plain)
		}
		// If an unmanifested remote file (e.g. from an earlier interrupted run)
		// already matches a local file's exact expected name and SHA-256, adopt
		// it under that local key so it classifies as in_sync with nothing to do.
		// If that exact local file is already matched by another identical remote
		// copy on Drive, ignore this redundant remote duplicate rather than
		// surfacing a spurious "New on Drive" conflict.
		if !known && strings.HasPrefix(key, "remote:") {
			redundantDup := false
			for _, lk := range localByNameHash[f.Name+"\x00"+plainHash] {
				if remote[lk] == nil {
					key = lk
					remotePath[key] = local[lk].Path
					remoteMetadata[key] = meta[lk]
					redundantDup = false
					break
				}
				redundantDup = true
			}
			if redundantDup && strings.HasPrefix(key, "remote:") {
				redundantRemoteDups++
				continue
			}
		}
		remote[key] = &f
		remoteHash[key] = plainHash
		keys[key] = true
	}
	// Second pass: match remaining unmanifested remote:* files by (same folder +
	// exact SHA-256) so local renames without a committed baseline become
	// in-place local_renamed -> rename-remote instead of re-uploading duplicates,
	// and any old-name copies left behind alongside an already-synced new name
	// become remote_duplicate -> trash-remote.
	inferredBaseline := map[string]Baseline{}
	remoteDuplicate := map[string]bool{}
	unmatchedLocalByDirHash := map[string][]string{}
	matchedLocalByDirHash := map[string]*catalog.PlanningFile{}
	localKeysSorted := make([]string, 0, len(local))
	for lk := range local {
		localKeysSorted = append(localKeysSorted, lk)
	}
	sort.Strings(localKeysSorted)
	for _, lk := range localKeysSorted {
		lf := local[lk]
		if lf == nil || lf.Private || lf.SHA256 == "" {
			continue
		}
		dh := path.Dir(lf.Path) + "\x00" + lf.SHA256
		if remote[lk] == nil {
			unmatchedLocalByDirHash[dh] = append(unmatchedLocalByDirHash[dh], lk)
		} else if matchedLocalByDirHash[dh] == nil {
			matchedLocalByDirHash[dh] = lf
		}
	}
	remoteOnlyKeys := make([]string, 0)
	for rk, rf := range remote {
		if rf == nil || !strings.HasPrefix(rk, "remote:") || isObfuscatedName(rf.Name) {
			continue
		}
		if _, inManifest := manifestItems[rf.ID]; inManifest {
			continue
		}
		remoteOnlyKeys = append(remoteOnlyKeys, rk)
	}
	sort.Strings(remoteOnlyKeys)
	for _, rk := range remoteOnlyKeys {
		rf := remote[rk]
		rhash := remoteHash[rk]
		rpath := remotePath[rk]
		if rf == nil || rhash == "" {
			continue
		}
		dh := path.Dir(rpath) + "\x00" + rhash
		if candidates := unmatchedLocalByDirHash[dh]; len(candidates) > 0 {
			lk := candidates[0]
			unmatchedLocalByDirHash[dh] = candidates[1:]
			lf := local[lk]
			m := meta[lk]
			remote[lk] = rf
			remoteHash[lk] = rhash
			remotePath[lk] = rpath
			remoteMetadata[lk] = m
			inferredBaseline[lk] = Baseline{
				Key:          lk,
				Path:         rpath,
				RemoteID:     rf.ID,
				Hash:         rhash,
				MetadataHash: digest(m),
				RemoteName:   rf.Name,
				File:         lf.ID,
				Photo:        lf.Photo,
				Version:      lf.Version,
				Bytes:        lf.Signature.Size,
			}
			if matchedLocalByDirHash[dh] == nil {
				matchedLocalByDirHash[dh] = lf
			}
			delete(remote, rk)
			delete(remoteHash, rk)
			delete(remotePath, rk)
			delete(remoteMetadata, rk)
			delete(keys, rk)
			continue
		}
		if keeper := matchedLocalByDirHash[dh]; keeper != nil {
			remoteDuplicate[rk] = true
			inferredBaseline[rk] = Baseline{
				Key:          rk,
				Path:         rpath,
				RemoteID:     rf.ID,
				Hash:         rhash,
				MetadataHash: digest(Metadata{}),
				RemoteName:   rf.Name,
				File:         keeper.ID,
				Photo:        keeper.Photo,
				Version:      keeper.Version,
				Bytes:        rf.Size,
			}
		}
	}
	for key := range keys {
		i := Item{Key: key, Path: remotePath[key], Local: local[key], Remote: remote[key]}
		var l, r, b *Baseline
		if f := local[key]; f != nil {
			m := meta[key]
			i.LocalMetadata = &m
			i.OutgoingMetadata = &m
			i.LocalHash = f.SHA256
			i.LocalMetadataHash = digest(m)
			i.Path = f.Path
			i.Bytes = f.Signature.Size
			expectedRemoteName := path.Base(f.Path)
			if f.Private {
				expectedRemoteName = obfuscatedPayloadName(key)
			}
			l = &Baseline{Path: f.Path, Hash: f.SHA256, MetadataHash: i.LocalMetadataHash, RemoteName: expectedRemoteName}
		}
		if f := remote[key]; f != nil {
			m := remoteMetadata[key]
			i.Metadata = &m
			i.IncomingMetadata = &m
			i.RemoteID = f.ID
			i.RemoteHash = remoteHash[key]
			i.RemoteMetadataHash = digest(m)
			if i.Path == "" {
				i.Path = remotePath[key]
			}
			if i.Bytes == 0 {
				i.Bytes = f.Size
			}
			r = &Baseline{Path: remotePath[key], Hash: i.RemoteHash, MetadataHash: i.RemoteMetadataHash, RemoteName: f.Name}
		}
		if common, ok := sel.Baseline[key]; ok {
			b = &common
			i.Baseline = b
			if i.Path == "" {
				i.Path = b.Path
			}
		} else if inferred, ok := inferredBaseline[key]; ok {
			b = &inferred
			i.Baseline = b
			if i.Path == "" {
				i.Path = b.Path
			}
		}
		if remoteDuplicate[key] {
			i.Classification = "remote_duplicate"
		} else {
			i.Classification = Classify(l, r, b)
		}
		i.Choices = choices(i.Classification)
		i.FieldChanges = fieldChanges(i)
		p.Items = append(p.Items, i)
		p.Bytes += i.Bytes
		if i.Classification == "in_sync" {
			p.SyncedBytes += i.Bytes
		} else {
			p.TransferBytes += i.Bytes
		}
	}
	sort.Slice(p.Items, func(i, j int) bool {
		a, b := strings.HasSuffix(p.Items[i].Key, ":sidecar"), strings.HasSuffix(p.Items[j].Key, ":sidecar")
		if a != b {
			return !a
		}
		return p.Items[i].Key < p.Items[j].Key
	})
	if redundantRemoteDups > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("Auto-resolved %d identical duplicate remote copy(s) already in sync on Google Drive.", redundantRemoteDups))
	}
	if len(p.Items) > MaxFiles || p.Bytes > MaxRunBytes {
		return Plan{}, ErrUnsupported
	}
	p.Snapshot = planSnapshot(p)
	if err := s.permit(ctx, sel, a.Epoch); err != nil {
		return Plan{}, err
	}
	if err := s.persistCurrent(); err != nil {
		return Plan{}, err
	}
	if persist {
		err = s.savePlan(ctx, &p)
	}
	return p, err
}

func within(prefix, name string) bool {
	return sourcePath(name) == nil && (prefix == "" || strings.HasPrefix(name, prefix+"/"))
}

func planSnapshot(p Plan) string {
	p.ID = ""
	p.State = ""
	p.Snapshot = ""
	p.JobID = ""
	p.ProcessedBytes = 0
	p.Error = ""
	return digest(struct {
		Items                              []itemDisk
		Epoch, Selection, Catalog          int64
		Manifest, ManifestID, ManifestHash string
	}{itemsForDigest(p.Items), p.Epoch, p.SelectionRevision, p.CatalogRevision, p.ManifestETag, p.ManifestID, p.ManifestHash})
}

func itemsForDigest(items []Item) []itemDisk {
	out := make([]itemDisk, 0, len(items))
	for _, i := range items {
		out = append(out, itemDisk{Item: i, LocalFile: i.Local, RemoteFile: i.Remote, Incoming: i.Metadata, Outgoing: i.LocalMetadata, Common: i.Baseline})
	}
	return out
}

func validateMetadata(m Metadata) error {
	if len(m.Comments) > 100 || len(m.Albums) > 100 || len(m.People) > 100 {
		return ErrUnsupported
	}
	seen := map[string]bool{}
	if m.Tags != nil {
		for _, tag := range *m.Tags {
			_, key, err := catalog.NormalizeTag(tag.Label)
			if err != nil || tag.ID == "" || len(tag.ID) > 128 || seen["t:"+tag.ID] || seen["label:"+key] {
				return ErrReview
			}
			seen["t:"+tag.ID] = true
			seen["label:"+key] = true
		}
	}
	for _, c := range m.Comments {
		if c.ID == "" || len(c.ID) > 128 || seen["c:"+c.ID] {
			return ErrReview
		}
		seen["c:"+c.ID] = true
		if err := (catalog.CommentInput{Source: c.Source, Readable: c.Source, Format: c.Format, Author: c.Author}).Validate(); err != nil {
			return err
		}
	}
	for _, a := range m.Albums {
		if a.ID == "" || len(a.ID) > 128 || seen["a:"+a.ID] {
			return ErrReview
		}
		seen["a:"+a.ID] = true
		if err := (catalog.Album{Kind: "manual", Name: a.Name, Description: a.Description}).Validate(); err != nil {
			return err
		}
	}
	if m.Version != nil {
		if _, err := catalog.ParseID(m.Version.Photo); err != nil {
			return ErrReview
		}
		if _, err := catalog.ParseID(m.Version.Version); err != nil {
			return ErrReview
		}
		if len(m.Version.Title) > 512 {
			return ErrReview
		}
		if m.Version.Position < 0 || m.Version.Position > 2147483447 {
			return ErrReview
		}
		if m.Version.Representation != "" {
			if _, err := catalog.ParseID(m.Version.Representation); err != nil {
				return ErrReview
			}
		}
		if m.Version.Role != "" && m.Version.Role != "original" && m.Version.Role != "raw" && m.Version.Role != "rendered" && m.Version.Role != "preview" {
			return ErrReview
		}
	}
	for _, face := range m.People {
		if face.ID == "" || len(face.ID) > 128 || len(face.Person) > 128 || face.State != "confirmed" && face.State != "unknown" && face.State != "ignored" && face.State != "not_face" {
			return ErrReview
		}
		if len(face.Name) > 128 || len(face.Region) > 1024 {
			return ErrReview
		}
		if (face.State == "confirmed") != (face.Person != "") || face.State == "confirmed" && strings.TrimSpace(face.Name) == "" {
			return ErrReview
		}
		var region geometry.Rect
		d := json.NewDecoder(bytes.NewReader(face.Region))
		d.DisallowUnknownFields()
		if err := d.Decode(&region); err != nil {
			return ErrReview
		}
		if err := region.Validate(); err != nil {
			return ErrReview
		}
	}
	return nil
}

func metadataConsent(sel Selection, m Metadata) error {
	if !sel.Comments && len(m.Comments) > 0 || !sel.Albums && len(m.Albums) > 0 || !sel.People && len(m.People) > 0 || !sel.Relationships && m.Version != nil || !sel.Tags && m.Tags != nil {
		return ErrReview
	}

	return nil
}

func metadataFields(m *Metadata) map[string]string {
	out := map[string]string{}
	if m == nil {
		return out
	}
	if m.Tags != nil {
		for _, tag := range *m.Tags {
			out["tag:"+tag.ID] = digest(tag)
		}
	}
	for _, c := range m.Comments {
		out["comment:"+c.ID] = digest(c)
	}
	for _, a := range m.Albums {
		out["album:"+a.ID] = digest(a)
	}
	for _, f := range m.People {
		out["face:"+f.ID] = digest(f)
	}
	if m.Version != nil {
		out["version:title"] = digest(m.Version.Title)
		out["version:preferred"] = digest(m.Version.Preferred)
		out["version:relationship"] = digest(struct{ Photo, Version string }{m.Version.Photo, m.Version.Version})
	}
	return out
}

func fieldChanges(i Item) []FieldChange {
	l, r := metadataFields(i.LocalMetadata), metadataFields(i.Metadata)
	b := map[string]string{}
	if i.Baseline != nil {
		b = metadataFields(i.Baseline.Metadata)
	}
	l["payload"] = i.LocalHash
	r["payload"] = i.RemoteHash
	if i.Baseline != nil {
		b["payload"] = i.Baseline.Hash
	}
	keys := map[string]bool{}
	for k := range l {
		keys[k] = true
	}
	for k := range r {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	out := make([]FieldChange, 0, len(keys))
	for k := range keys {
		class := "equal"
		switch {
		case i.Baseline == nil && l[k] != r[k]:
			class = "no_baseline"
		case l[k] != b[k] && r[k] != b[k] && l[k] != r[k]:
			class = "conflict"
		case l[k] != b[k] && r[k] != b[k]:
			class = "both"
		case l[k] != b[k]:
			class = "local"
		case r[k] != b[k]:
			class = "remote"
		}
		out = append(out, FieldChange{Field: k, Classification: class})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Field < out[b].Field })
	return out
}
