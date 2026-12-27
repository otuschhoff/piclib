package drivesync

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

const (
	catalogBackupPrefix  = ".piclib-catalog-backup."
	catalogBackupSuffix  = ".sqlite.gz"
	maxRetainedDBBackups = 3
)

func isCatalogBackup(name string) bool {
	return strings.HasPrefix(name, catalogBackupPrefix) && strings.HasSuffix(name, catalogBackupSuffix)
}

func catalogBackupName(now time.Time) string {
	return fmt.Sprintf("%s%s%s", catalogBackupPrefix, now.UTC().Format("20060102T150405Z"), catalogBackupSuffix)
}

// BackupCatalog creates an on-demand consistent gzipped SQLite snapshot of the
// catalog database and uploads it into the selection's Google Drive folder,
// retaining the latest 3 snapshots.
func (s *Service) BackupCatalog(ctx context.Context, selectionID string) (Selection, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := s.owner(ctx); err != nil {
		return Selection{}, err
	}
	sel, err := s.selection(ctx, selectionID)
	if err != nil {
		return Selection{}, err
	}
	provider, a, err := s.client(ctx)
	if err != nil {
		return Selection{}, err
	}
	if err := s.permit(ctx, sel, a.Epoch); err != nil {
		return Selection{}, err
	}
	if err := s.uploadCatalogBackup(ctx, &sel, provider); err != nil {
		return Selection{}, err
	}
	return sel, nil
}

func (s *Service) uploadCatalogBackup(ctx context.Context, sel *Selection, provider Provider) error {
	stageDir, err := os.MkdirTemp("", "piclib-drive-db-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	dbPath := filepath.Join(stageDir, "catalog.sqlite")
	if err := s.cfg.Store.BackupSQLite(ctx, dbPath); err != nil {
		return fmt.Errorf("snapshot catalog for Drive backup: %w", err)
	}
	f, err := os.Open(dbPath)
	if err != nil {
		return err
	}
	var gzBuf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&gzBuf, gzip.DefaultCompression)
	if err != nil {
		f.Close()
		return err
	}
	_, copyErr := io.Copy(gw, f)
	closeFileErr := f.Close()
	closeGzErr := gw.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeFileErr != nil {
		return closeFileErr
	}
	if closeGzErr != nil {
		return closeGzErr
	}
	payload := gzBuf.Bytes()
	if int64(len(payload)) > MaxFileBytes {
		return fmt.Errorf("%w: compressed catalog backup (%d bytes) exceeds 128 MiB Drive file limit", ErrUnsupported, len(payload))
	}

	now := time.Now().UTC()
	name := catalogBackupName(now)
	id, err := provider.GenerateID(ctx)
	if err != nil {
		return err
	}
	intent := uuid.NewString()
	uploaded, err := provider.Upload(ctx, driveprovider.UploadRequest{
		ID:       id,
		ParentID: sel.FolderID,
		Name:     name,
		MIMEType: "application/gzip",
		Intent:   intent,
		Content:  payload,
	})
	if err != nil {
		return err
	}
	if uploaded.ID == "" {
		return ErrReview
	}

	// Retain the latest maxRetainedDBBackups snapshots in the Drive folder and
	// best-effort move older backups to Drive Trash.
	if listed, listErr := provider.ListAll(ctx, sel.FolderID); listErr == nil {
		var backups []driveprovider.File
		for _, item := range listed {
			if !item.Trashed && item.OwnedByMe && isCatalogBackup(item.Name) {
				backups = append(backups, item)
			}
		}
		sort.Slice(backups, func(i, j int) bool { return backups[i].Name > backups[j].Name })
		for _, old := range backups[min(len(backups), maxRetainedDBBackups):] {
			if old.ID == uploaded.ID {
				continue
			}
			target := old
			if target.ETag == "" {
				if fetched, gErr := provider.Get(ctx, target.ID); gErr == nil {
					target.ETag = fetched.ETag
				}
			}
			if target.ETag != "" {
				_, _ = provider.Trash(ctx, target.ID, target.ETag, uuid.NewString())
			}
		}
	}

	sel.CatalogBackupAt = now.Format(time.RFC3339Nano)
	sel.CatalogBackupBytes = int64(len(payload))
	return s.saveSelection(ctx, sel)
}
