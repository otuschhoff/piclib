package preservation

import (
	"context"
	"fmt"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func (s *Service) ResumeExport(ctx context.Context, id string, consent bool) (ExportStatus, error) {
	if !consent {
		return ExportStatus{}, fmt.Errorf("%w: fresh unchanged-original metadata disclosure consent required", catalog.ErrInvariant)
	}
	directory, err := s.exportDirectory(id)
	if err != nil {
		return ExportStatus{}, err
	}
	s.mu.Lock()
	run, err := loadRun(directory)
	s.mu.Unlock()
	if err != nil {
		return ExportStatus{}, err
	}
	if run.ID != id || run.Options.ID != id {
		return ExportStatus{}, catalog.ErrInvariant
	}
	seen := map[catalog.ID]bool{}
	for _, input := range run.Sources {
		if seen[input.Root.ID] {
			continue
		}
		seen[input.Root.ID] = true
		current, err := s.Store.AuthorizedRoot(ctx, input.Root.ID)
		if err != nil {
			return ExportStatus{}, err
		}
		if !current.Active || current.Revision != input.Root.Revision {
			return ExportStatus{}, fmt.Errorf("%w: root authorization changed; create a fresh verified export", catalog.ErrConflict)
		}
	}
	status, err := s.StartExport(ctx, run.Options)
	if err != nil {
		return ExportStatus{}, err
	}
	for _, job := range status.Jobs {
		switch job.State {
		case "cancelled", "failed", "completed_with_errors":
			if err := s.Store.ControlJob(ctx, job.ID, job.Revision, true); err != nil {
				return ExportStatus{}, err
			}
		}
	}
	return s.ExportStatus(ctx, id)
}
