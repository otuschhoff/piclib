package drivesync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type Folder struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
}
type folderIntent struct {
	ID, Name, Intent string
	Complete         bool
}

// CreateFolder creates only a new app-owned top-level My Drive folder after
// explicit owner approval. An ambiguous response is reconciled by stable ID.
func (s *Service) CreateFolder(ctx context.Context, name string) (Folder, error) {
	s.admission.Lock()
	defer s.admission.Unlock()
	if err := s.owner(ctx); err != nil {
		return Folder{}, err
	}
	if name == "" || name != strings.TrimSpace(name) || len(name) > 128 || !utf8.ValidString(name) || strings.ContainsAny(name, "/\\") {
		return Folder{}, fmt.Errorf("%w: Google Drive folder name must be 1-128 trimmed UTF-8 bytes without slashes", catalog.ErrInvariant)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return Folder{}, fmt.Errorf("%w: Google Drive folder name must not contain control characters", catalog.ErrInvariant)
		}
	}
	provider, a, err := s.client(ctx)
	if err != nil {
		return Folder{}, err
	}
	stored, revision, err := s.loadAccount(ctx)
	if err != nil {
		return Folder{}, err
	}
	if !stored.Connected || stored.ID != a.ID || stored.Epoch != a.Epoch {
		return Folder{}, ErrDisconnected
	}
	a = stored
	var intent folderIntent
	for _, i := range a.Folders {
		if i.Name == name && !i.Complete {
			intent = i
			break
		}
	}
	if intent.ID == "" {
		id, err := provider.GenerateID(ctx)
		if err != nil {
			return Folder{}, err
		}
		intent = folderIntent{ID: id, Name: name, Intent: uuid.NewString()}
		if len(a.Folders) >= 8 {
			removed := false
			for i, old := range a.Folders {
				if old.Complete {
					a.Folders = append(a.Folders[:i], a.Folders[i+1:]...)
					removed = true
					break
				}
			}
			if !removed {
				return Folder{}, catalog.ErrBusy
			}
		}
		a.Folders = append(a.Folders, intent)
		revision, err = s.save(ctx, "account", "account", revision, a)
		if err != nil {
			return Folder{}, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	runID := "folder:" + intent.ID
	s.mu.Lock()
	s.running[runID] = cancel
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.running, runID); s.mu.Unlock() }()
	current, _, err := s.loadAccount(ctx)
	if err != nil {
		return Folder{}, err
	}
	if !current.Connected || current.ID != a.ID || current.Epoch != a.Epoch {
		return Folder{}, ErrDisconnected
	}
	if err := s.owner(ctx); err != nil {
		return Folder{}, err
	}
	file, err := provider.Get(ctx, intent.ID)
	var pe *driveprovider.Error
	if errors.As(err, &pe) && pe.Kind == driveprovider.NotFound {
		// Pass empty parentID so Drive creates a top-level My Drive folder without
		// probing "root" via files.get (which returns 404 under the narrow drive.file scope).
		file, err = provider.CreateFolder(ctx, intent.ID, intent.Name, "", intent.Intent)
	}
	if err != nil {
		return Folder{}, err
	}
	if file.ID != intent.ID || file.Name != intent.Name || file.MIMEType != driveprovider.FolderMIME || file.Trashed || !file.OwnedByMe || file.DriveID != "" || file.AppProperties[driveprovider.OperationKey] != intent.Intent {
		return Folder{}, ErrReview
	}
	if len(file.Parents) != 1 {
		return Folder{}, ErrReview
	}
	if a.MyDriveRoot != "" && a.MyDriveRoot != file.Parents[0] {
		return Folder{}, ErrReview
	}
	a.MyDriveRoot = file.Parents[0]
	current, _, err = s.loadAccount(ctx)
	if err != nil {
		return Folder{}, err
	}
	if !current.Connected || current.ID != a.ID || current.Epoch != a.Epoch {
		return Folder{}, ErrDisconnected
	}
	for i := range a.Folders {
		if a.Folders[i].ID == intent.ID {
			a.Folders[i].Complete = true
		}
	}
	if _, err := s.save(ctx, "account", "account", revision, a); err != nil {
		return Folder{}, err
	}
	return Folder{ID: file.ID, Name: file.Name, Account: a.ID}, nil
}
