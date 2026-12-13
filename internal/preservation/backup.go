package preservation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/faceai"
	"github.com/otuschhoff/piclib/internal/source"
)

type Service struct {
	mu            sync.Mutex
	Store         *catalog.Store
	Library       string
	WithStateLock func(context.Context, func() error) error
}
type BackupOptions struct {
	Consent    bool
	Biometrics bool
}
type Backup struct {
	ID       string   `json:"id"`
	Manifest Manifest `json:"manifest"`
}
type RestoreOptions struct {
	Library   string
	HighWater catalog.HighWater
}

func privateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return fmt.Errorf("preservation state must be a private regular directory")
	}
	return nil
}
func (s *Service) Backup(ctx context.Context, options BackupOptions) (out Backup, result error) {
	if !options.Consent {
		return out, fmt.Errorf("%w: explicit private-catalog backup consent required", catalog.ErrInvariant)
	}
	if s.WithStateLock == nil {
		return out, fmt.Errorf("private snapshot filesystem barrier unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	artifacts, err := s.Artifacts()
	if err != nil {
		return out, err
	}
	if len(artifacts.Backups) >= 16 {
		return out, fmt.Errorf("%w: retain at most 16 private backup artifacts; download and explicitly delete an older artifact first", catalog.ErrInvariant)
	}
	directory := filepath.Join(s.Library, "preservation")
	if err := privateDirectory(directory); err != nil {
		return out, err
	}
	stage, err := os.MkdirTemp(directory, ".snapshot-")
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(stage)) }()
	out.ID = uuid.NewString()
	err = s.WithStateLock(ctx, func() error {
		return s.Store.Snapshot(ctx, filepath.Join(stage, "catalog.sqlite"), func(inventory catalog.SnapshotInventory) error {
			out.Manifest = Manifest{Format: "piclib-backup-v1", Library: inventory.Info.UUID, Schema: inventory.Info.SchemaVersion, HighWater: inventory.HighWater, Biometrics: options.Biometrics, Members: []Member{}, Warnings: inventory.Warnings}
			out.Manifest.Warnings = append(out.Manifest.Warnings, "Private backup contains owner credential hash, comments, histories, location, people and opaque source artifacts. It is not a privacy-filtered sharing export or encrypted archive.")
			if options.Biometrics && inventory.Embeddings > 0 {
				keyPath := filepath.Join(s.Library, "optional-ai", "embeddings.key")
				info, err := os.Lstat(keyPath)
				if err != nil {
					return fmt.Errorf("biometric key is required to back up retained embeddings")
				}
				if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 32 {
					return fmt.Errorf("unsafe biometric backup key")
				}
				key, err := os.ReadFile(keyPath)
				if err != nil {
					return err
				}
				if err := privateDirectory(filepath.Join(stage, "optional-ai")); err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join(stage, "optional-ai", "embeddings.key"), key, 0600); err != nil {
					return err
				}
				member, err := hashMember(ctx, stage, "optional-ai/embeddings.key")
				if err != nil {
					return err
				}
				out.Manifest.Members = append(out.Manifest.Members, member)
			}
			if !options.Biometrics {
				out.Manifest.Warnings = append(out.Manifest.Warnings, "Biometric embeddings and key are excluded; recognition must be re-enabled and selected files reanalyzed after restore.")
			}
			if len(inventory.Uploads) > 0 {
				root, err := source.UploadRoot(s.Library, false)
				if err != nil {
					return err
				}
				for _, upload := range inventory.Uploads {
					id, err := uuid.Parse(upload.ID)
					if err != nil || id.String() != upload.ID {
						return fmt.Errorf("invalid staged upload identifier")
					}
					name := upload.ID + strings.ToLower(path.Ext(upload.Name))
					memberName := "staging/uploads/" + name
					if err := privateDirectory(filepath.Join(stage, "staging", "uploads")); err != nil {
						return err
					}
					file, err := os.OpenFile(filepath.Join(stage, filepath.FromSlash(memberName)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if err != nil {
						return err
					}
					verifier := &source.Verifier{}
					err = verifier.WithFile(ctx, root, name, upload.Signature, func(input *os.File) error {
						_, err := copyContext(ctx, file, input, upload.Bytes)
						return err
					})
					if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
						return err
					}
					member, err := hashMember(ctx, stage, memberName)
					if err != nil {
						return err
					}
					if member.Bytes != upload.Bytes || member.SHA256 != upload.SHA256 {
						return fmt.Errorf("staged upload changed during backup")
					}
					out.Manifest.Members = append(out.Manifest.Members, member)
				}
			}
			return nil
		})
	})
	if err != nil {
		return out, err
	}
	if err := catalog.PrepareSnapshotDatabase(ctx, filepath.Join(stage, "catalog.sqlite"), options.Biometrics); err != nil {
		return out, err
	}
	for _, member := range out.Manifest.Members {
		if member.Name == "optional-ai/embeddings.key" {
			key, err := os.ReadFile(filepath.Join(stage, "optional-ai", "embeddings.key"))
			if err != nil {
				return out, err
			}
			if err := faceai.ValidateBackupBiometrics(ctx, filepath.Join(stage, "catalog.sqlite"), key); err != nil {
				return out, err
			}
		}
	}
	member, err := hashMember(ctx, stage, "catalog.sqlite")
	if err != nil {
		return out, err
	}
	out.Manifest.Members = append([]Member{member}, out.Manifest.Members...)
	if err := writeArchive(ctx, stage, filepath.Join(directory, out.ID+".tar.gz"), out.Manifest); err != nil {
		return out, err
	}
	return out, nil
}
func (s *Service) OpenBackup(id string) (*os.File, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return nil, catalog.ErrInvariant
	}
	target := filepath.Join(s.Library, "preservation", id+".tar.gz")
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, catalog.ErrNotFound
		}
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, fmt.Errorf("unsafe private backup artifact")
	}
	return os.Open(target)
}

func RestoreBackup(ctx context.Context, input io.Reader, destination string, options RestoreOptions) (out Manifest, result error) {
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return out, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return out, err
	}
	absolute = filepath.Join(parent, filepath.Base(absolute))
	if _, err := os.Lstat(absolute); !errors.Is(err, os.ErrNotExist) {
		return out, fmt.Errorf("restore requires a new nonexistent library directory")
	}
	stage, err := os.MkdirTemp(parent, ".piclib-restore-")
	if err != nil {
		return out, err
	}
	defer func() {
		if stage != "" {
			result = errors.Join(result, os.RemoveAll(stage))
		}
	}()
	manifest, err := unpackArchive(ctx, input, stage)
	if err != nil {
		return out, err
	}
	if manifest.Format != "piclib-backup-v1" || len(manifest.Portable) > 0 {
		return out, fmt.Errorf("native backup archive required")
	}
	if options.Library != "" && options.Library != manifest.Library {
		return out, fmt.Errorf("retained watermark belongs to a different library")
	}
	catalogPresent := false
	keyPresent := false
	for _, member := range manifest.Members {
		switch {
		case member.Name == "catalog.sqlite":
			catalogPresent = true
		case member.Name == "optional-ai/embeddings.key":
			keyPresent = true
		case strings.HasPrefix(member.Name, "staging/uploads/"):
			if strings.Contains(strings.TrimPrefix(member.Name, "staging/uploads/"), "/") {
				return out, fmt.Errorf("invalid staged upload backup member")
			}
		default:
			return out, fmt.Errorf("unexpected native backup member")
		}
	}
	if !catalogPresent || keyPresent && !manifest.Biometrics {
		return out, fmt.Errorf("inconsistent backup component scope")
	}
	store, err := catalog.Open(ctx, stage)
	if err != nil {
		return out, err
	}
	closed := false
	defer func() {
		if !closed {
			result = errors.Join(result, store.Close())
		}
	}()
	info, err := store.Info(ctx)
	if err != nil {
		return out, err
	}
	if info.UUID != manifest.Library || manifest.Schema < 1 || manifest.Schema > info.SchemaVersion {
		return out, fmt.Errorf("backup identity/schema differs from manifest")
	}
	stats, err := store.AIStats(ctx)
	if err != nil {
		return out, err
	}
	if stats.Embeddings > 0 && (!manifest.Biometrics || !keyPresent) {
		return out, fmt.Errorf("backup embeddings cannot be restored without their explicitly included key")
	}
	if keyPresent {
		key, err := os.ReadFile(filepath.Join(stage, "optional-ai", "embeddings.key"))
		if err != nil {
			return out, err
		}
		if len(key) != 32 {
			return out, fmt.Errorf("invalid restored biometric key")
		}
		if err := faceai.ValidateBackupBiometrics(ctx, filepath.Join(stage, "catalog.sqlite"), key); err != nil {
			return out, err
		}
	}
	if err := store.PrepareRestoredSnapshot(ctx, manifest.HighWater); err != nil {
		return out, err
	}
	if err := store.ReconcileCounters(ctx, options.HighWater); err != nil {
		return out, err
	}
	if err := rebindUploads(ctx, store, stage, manifest.Members); err != nil {
		return out, err
	}
	if err := store.Close(); err != nil {
		closed = true
		return out, err
	}
	closed = true
	if _, err := os.Lstat(absolute); !errors.Is(err, os.ErrNotExist) {
		return out, fmt.Errorf("restore destination appeared before publication")
	}
	if err := publishPath(stage, absolute); err != nil {
		return out, err
	}
	stage = ""
	return manifest, nil
}
