package drivesync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metasync"
	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Service) downloadSidecar(ctx context.Context, p *Plan, sel Selection, i Item, provider Provider, permit func() error) (Baseline, bool, error) {
	if !strings.HasSuffix(i.Key, ":sidecar") {
		return Baseline{}, false, ErrUnsupported
	}
	partner := strings.TrimSuffix(i.Key, ":sidecar")
	var main *catalog.PlanningFile
	if done := p.Progress[partner]; done.Result != nil {
		files, err := s.cfg.Store.DriveFiles(ctx, sel.RootID, sel.Subpath)
		if err != nil {
			return Baseline{}, false, err
		}
		for _, f := range files {
			if f.ID == done.Result.File {
				copy := f
				main = &copy
			}
		}
	}
	if main == nil {
		for _, other := range p.Items {
			if other.Key == partner {
				main = other.Local
			}
		}
	}
	if main == nil {
		return Baseline{}, false, ErrReview
	}
	root, err := s.cfg.Store.AuthorizedRoot(ctx, sel.RootID)
	if err != nil {
		return Baseline{}, false, err
	}
	checkpoint := p.Progress[i.Key]
	if checkpoint.OperationID == "" {
		checkpoint.OperationID = uuid.NewString()
		p.Progress[i.Key] = checkpoint
		if err := s.savePlan(ctx, p); err != nil {
			return Baseline{}, false, err
		}
	}
	op, err := s.cfg.Store.Operation(ctx, checkpoint.OperationID)
	if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		data, verified, err := downloadRemote(ctx, provider, *i.Remote, 4<<20)
		if err != nil {
			return Baseline{}, false, err
		}
		if hash(data) != i.RemoteHash || !sameListedRemote(*i.Remote, verified) {
			return Baseline{}, false, ErrReview
		}
		fields, err := metasync.ParseXMP(data)
		if err != nil {
			return Baseline{}, false, err
		}
		if err := permit(); err != nil {
			return Baseline{}, false, err
		}
		if err := s.recheckLocal(ctx, sel, *main); err != nil {
			return Baseline{}, false, err
		}
		dest := main.Path + ".xmp"
		var old *source.Signature
		oldHash := ""
		if i.Local != nil {
			dest = i.Local.Path
			sig, err := root.Source.Inspect(dest)
			if err != nil || !source.Matches(sig, i.Local.Signature) {
				return Baseline{}, false, errors.Join(ErrReview, err)
			}
			old = &sig
			oldHash = i.LocalHash
		}
		if !within(sel.Subpath, dest) {
			return Baseline{}, false, ErrReview
		}
		photo, err := s.cfg.Store.Photo(ctx, main.Photo)
		if err != nil {
			return Baseline{}, false, err
		}
		packed, err := json.Marshal(fields)
		if err != nil {
			return Baseline{}, false, err
		}
		f := catalog.OperationFile{SourceRoot: &sel.RootID, SourceRevision: sel.RootRevision, Source: main.Path, SourceFile: &main.ID, SourceFileRevision: main.Revision, Signature: main.Signature, SHA256: main.SHA256, Destination: dest}
		operationPaths(&f, checkpoint.OperationID)
		prior, err := s.cfg.Store.MetadataBaseline(ctx, main.ID, dest)
		if err != nil {
			return Baseline{}, false, err
		}
		guard := &catalog.MetadataSyncGuard{Photo: main.Photo, PhotoRevision: photo.Revision, Existing: old, ExistingHash: oldHash, NewHash: i.RemoteHash, NewBytes: int64(len(data)), Packet: string(data), Fields: packed, Prior: prior}
		revision, err := s.cfg.Store.CatalogRevision(ctx)
		if err != nil {
			return Baseline{}, false, err
		}
		op, err = s.cfg.Store.CreateOperation(ctx, catalog.Operation{ID: checkpoint.OperationID, RequestHash: digest(struct{ Plan, Key string }{p.ID, i.Key}), Mode: "copy", Plan: catalog.OperationPlan{Destination: root, Files: []catalog.OperationFile{f}, Metadata: guard}}, revision)
		if err != nil {
			return Baseline{}, false, err
		}
	} else if err != nil {
		return Baseline{}, false, err
	}
	if op.State != "completed" {
		return Baseline{}, true, nil
	}
	b := Baseline{Key: i.Key, Path: op.Plan.Files[0].Destination, RemoteID: i.Remote.ID, RemoteName: i.Remote.Name, Hash: i.RemoteHash, MetadataHash: digest(Metadata{}), File: main.ID, Photo: main.Photo, Version: main.Version, Bytes: i.Remote.Size}
	return b, false, nil
}
