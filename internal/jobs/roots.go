package jobs

import (
	"context"
	"fmt"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func Authorize(ctx context.Context, store *catalog.Store, library, path string) (catalog.AuthorizedRoot, error) {
	root, err := source.Authorize(path, library)
	if err != nil {
		return catalog.AuthorizedRoot{}, source.Classify(err)
	}
	return store.AuthorizeRoot(ctx, root)
}

// ConfigureRoots runs before recovery starts workers, so startup revocations win.
func ConfigureRoots(ctx context.Context, store *catalog.Store, library string, revoke, authorize []string) error {
	for _, raw := range revoke {
		id, err := catalog.ParseID(raw)
		if err != nil {
			return fmt.Errorf("invalid root ID: %w", err)
		}
		root, err := store.AuthorizedRoot(ctx, id)
		if err != nil {
			return err
		}
		if root.Active {
			if err := store.RevokeRoot(ctx, id, root.Revision); err != nil {
				return err
			}
		}
	}
	for _, path := range authorize {
		if _, err := Authorize(ctx, store, library, path); err != nil {
			return err
		}
	}
	return nil
}
