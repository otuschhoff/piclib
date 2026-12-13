package preservation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
)

type Artifacts struct {
	Backups []string
	Exports []string
}

func (s *Service) Artifacts() (out Artifacts, err error) {
	out = Artifacts{Backups: []string{}, Exports: []string{}}
	dir, err := os.Open(filepath.Join(s.Library, "preservation"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	names, readErr := dir.Readdirnames(1001)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	if err := errors.Join(readErr, dir.Close()); err != nil {
		return out, err
	}
	if len(names) > 1000 {
		return out, fmt.Errorf("%w: preservation directory budget exceeded", catalog.ErrInvariant)
	}
	for _, name := range names {
		if strings.HasSuffix(name, ".tar.gz") {
			id := strings.TrimSuffix(name, ".tar.gz")
			if parsed, err := uuid.Parse(id); err == nil && parsed.String() == id {
				out.Backups = append(out.Backups, id)
			}
		} else if strings.HasPrefix(name, "export-") {
			id := strings.TrimPrefix(name, "export-")
			if parsed, err := uuid.Parse(id); err == nil && parsed.String() == id {
				out.Exports = append(out.Exports, id)
			}
		}
	}
	slices.Sort(out.Backups)
	slices.Sort(out.Exports)
	return out, nil
}
func (s *Service) DeleteArtifact(ctx context.Context, kind, id string, confirmed bool) error {
	if !confirmed {
		return catalog.ErrInvariant
	}
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return catalog.ErrInvariant
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind == "backup" {
		return os.Remove(filepath.Join(s.Library, "preservation", id+".tar.gz"))
	}
	if kind != "export" {
		return catalog.ErrInvariant
	}
	directory, err := s.exportDirectory(id)
	if err != nil {
		return err
	}
	run, err := loadRun(directory)
	if err != nil {
		return err
	}
	for _, jobID := range run.Jobs {
		job, err := s.Store.Job(ctx, jobID)
		if err != nil {
			return err
		}
		switch job.State {
		case "queued", "running", "cancel_requested", "interrupted":
			return catalog.ErrBusy
		}
	}
	return os.RemoveAll(directory)
}
