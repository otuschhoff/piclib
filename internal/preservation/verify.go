package preservation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

type Verification struct {
	Library   string
	Schema    int
	Members   int
	Roots     int
	Journals  int
	Unsettled int
	Warnings  []string
}
type SampleVerification struct {
	File     catalog.ID
	Root     catalog.ID
	Path     string
	Expected string
	Actual   string
	State    string
}

func (s *Service) VerifyBackup(ctx context.Context, id string) (out Verification, result error) {
	file, err := s.OpenBackup(id)
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	stage, err := os.MkdirTemp(filepath.Join(s.Library, "preservation"), ".verify-")
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(stage)) }()
	target := filepath.Join(stage, "restored")
	manifest, err := RestoreBackup(ctx, file, target, RestoreOptions{})
	if err != nil {
		return out, err
	}
	store, err := catalog.Open(ctx, target)
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	roots, err := store.AuthorizedRoots(ctx)
	if err != nil {
		return out, err
	}
	for _, root := range roots {
		if root.Active {
			return out, fmt.Errorf("restored source grant was not disabled")
		}
	}
	total, unsettled, err := store.RecoveryInventory(ctx)
	if err != nil {
		return out, err
	}
	info, err := store.Info(ctx)
	if err != nil {
		return out, err
	}
	return Verification{Library: info.UUID, Schema: info.SchemaVersion, Members: len(manifest.Members), Roots: len(roots), Journals: total, Unsettled: unsettled, Warnings: append(manifest.Warnings, "All archived component hashes, catalog identity/migrations, integrity/foreign keys, restored staging and optional biometric key were verified. External roots and checkpoint files were not read; approve roots afresh and explicitly verify source samples after restore.")}, nil
}
func (s *Service) VerifySources(ctx context.Context, ids []catalog.ID) (out []SampleVerification, err error) {
	if len(ids) < 1 || len(ids) > 16 {
		return nil, catalog.ErrInvariant
	}
	out = []SampleVerification{}
	seen := map[catalog.ID]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, catalog.ErrInvariant
		}
		seen[id] = true
		grant, err := s.Store.AuthorizedRoot(ctx, id)
		if err != nil {
			return nil, err
		}
		if !grant.Active {
			return nil, catalog.ErrConflict
		}
		files, err := s.Store.VerificationSamples(ctx, id, 3)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			sample := SampleVerification{File: file.ID, Root: id, Path: file.RelativePath, Expected: file.SHA256}
			sig, err := grant.Source.Inspect(file.RelativePath)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				sample.State = source.Classify(err).Code
			} else {
				result, err := (&source.Verifier{}).Verify(ctx, grant.Source, file.RelativePath, sig, func(int64) error {
					latest, err := s.Store.AuthorizedRoot(ctx, id)
					if err != nil {
						return err
					}
					if !latest.Active || latest.Revision != grant.Revision {
						return catalog.ErrConflict
					}
					return ctx.Err()
				})
				if err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					if errors.Is(err, catalog.ErrConflict) {
						return nil, err
					}
					sample.State = source.Classify(err).Code
				} else {
					sample.Actual = result.SHA256
					sample.State = "verified"
					if result.SHA256 != file.SHA256 {
						sample.State = "hash_mismatch"
					}
				}
			}
			current, err := s.Store.ObservedFile(ctx, file.ID)
			if err != nil {
				return nil, err
			}
			if current.Revision != file.Revision || current.SHA256 != file.SHA256 {
				return nil, catalog.ErrConflict
			}
			latest, err := s.Store.AuthorizedRoot(ctx, id)
			if err != nil {
				return nil, err
			}
			if !latest.Active || latest.Revision != grant.Revision {
				return nil, catalog.ErrConflict
			}
			out = append(out, sample)
		}
	}
	return out, nil
}
