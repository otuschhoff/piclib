package synchronization

import (
	"context"
	"fmt"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func Recheck(ctx context.Context, store *catalog.Store, p catalog.ImportPreview) error {
	if p.Plan.Metadata == nil || len(p.Plan.Files) != 1 {
		return catalog.ErrInvariant
	}
	revision, err := store.CatalogRevision(ctx)
	if err != nil {
		return err
	}
	if revision != p.Revision {
		return catalog.ErrConflict
	}
	g, f := p.Plan.Metadata, p.Plan.Files[0]
	grant, err := store.AuthorizedRoot(ctx, p.Plan.Destination.ID)
	if err != nil {
		return err
	}
	if !grant.Active || grant.Revision != p.Plan.Destination.Revision || grant.Source.Identity != p.Plan.Destination.Source.Identity {
		return catalog.ErrConflict
	}
	verified, err := (&source.Verifier{}).Verify(ctx, grant.Source, f.Source, f.Signature, nil)
	if err != nil {
		return err
	}
	if verified.SHA256 != f.SHA256 {
		return catalog.ErrConflict
	}
	if g.Existing == nil {
		state, err := grant.Source.InspectDestination(ctx, []string{f.Destination})
		if err != nil {
			return err
		}
		if len(state.Collisions) > 0 || len(state.Issues) > 0 || state.ReadOnly {
			return fmt.Errorf("%w: XMP destination changed", catalog.ErrConflict)
		}
	} else {
		verified, err := (&source.Verifier{}).Verify(ctx, grant.Source, f.Destination, *g.Existing, nil)
		if err != nil {
			return err
		}
		if verified.SHA256 != g.ExistingHash {
			return catalog.ErrConflict
		}
	}
	return nil
}
