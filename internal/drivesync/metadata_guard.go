package drivesync

import "context"

func (s *Service) guardOriginalAnnotations(ctx context.Context, sel Selection, p *Plan, i Item) error {
	if i.Local == nil || i.LocalMetadata == nil {
		return nil
	}
	actual, err := s.metadata(ctx, sel, *i.Local)
	if err != nil {
		return err
	}
	actual.Version = nil
	base := *i.LocalMetadata
	base.Version = nil
	if digest(actual) == digest(base) {
		return nil
	}
	// Earlier imports in this plan may have deliberately changed shared
	// photo-level annotations. Preserve the old edition/representation scopes.
	for _, checkpoint := range p.Progress {
		if checkpoint.Result == nil || checkpoint.Metadata == nil || checkpoint.Result.Photo != i.Local.Photo {
			continue
		}
		expected := base
		expected.Comments = nil
		for _, c := range base.Comments {
			if c.VersionScoped {
				expected.Comments = append(expected.Comments, c)
			}
		}
		for _, c := range checkpoint.Metadata.Comments {
			if !c.VersionScoped {
				expected.Comments = append(expected.Comments, c)
			}
		}
		expected.Albums = checkpoint.Metadata.Albums
		expected.Tags = checkpoint.Metadata.Tags
		if digest(actual) == digest(expected) {
			return nil
		}
	}
	return ErrReview
}
