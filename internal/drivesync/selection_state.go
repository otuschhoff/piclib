package drivesync

import "context"

func (s *Service) SetSelectionState(ctx context.Context, id string, enabled bool) (Selection, error) {
	s.admission.Lock()
	defer s.admission.Unlock()
	if err := s.owner(ctx); err != nil {
		return Selection{}, err
	}
	sel, err := s.selection(ctx, id)
	if err != nil {
		return Selection{}, err
	}
	if enabled {
		// Reconfirmation refreshes current account/root authority and increments
		// the selection revision. Old plans cannot resume; a new preview is due.
		return s.SaveSelection(ctx, sel)
	}
	sel.Enabled = false
	sel.State = "paused"
	if err := s.saveSelection(ctx, &sel); err != nil {
		return Selection{}, err
	}
	plans, err := s.History(ctx)
	if err != nil {
		return sel, err
	}
	for _, p := range plans {
		if p.SelectionID != id || p.State == "verified" || p.State == "superseded" {
			continue
		}
		s.mu.Lock()
		if cancel := s.running[p.ID]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
		p.State = "paused"
		if err := s.savePlan(ctx, &p); err != nil {
			return sel, err
		}
		if err := s.cancelPlanJobs(ctx, p); err != nil {
			return sel, err
		}
	}
	return sel, nil
}
