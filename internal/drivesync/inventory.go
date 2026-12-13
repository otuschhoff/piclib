package drivesync

import (
	"context"
	"errors"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

// Drive's v3 list omits the native-v2 conditional validator. Bind a Get token
// only to the exact listed immutable identity; never equate a missing token
// with a changed reviewed token. Unchanged in-run identities reuse that proof.
func remoteInventory(ctx context.Context, p Provider, folder string, cache map[string]driveprovider.File) ([]driveprovider.File, error) {
	for attempt := range 6 {
		files, err := bindRemoteInventory(ctx, p, folder, cache)
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.Conflict || attempt == 5 {
			return files, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(1<<attempt) * 100 * time.Millisecond):
		}
	}
	return nil, ErrReview
}

func bindRemoteInventory(ctx context.Context, p Provider, folder string, cache map[string]driveprovider.File) ([]driveprovider.File, error) {
	files, err := p.ListAll(ctx, folder)
	if err != nil {
		return nil, err
	}
	for i, listed := range files {
		if listed.ETag != "" || listed.HeadRevisionID == "" {
			continue
		}
		current, ok := cache[listed.ID]
		if !ok || !sameListedRemote(listed, current) {
			current, err = p.Get(ctx, listed.ID)
			if err != nil {
				return nil, err
			}
			if !sameListedRemote(listed, current) {
				return nil, &driveprovider.Error{Kind: driveprovider.Conflict, Operation: "inventory-validator-bind"}
			}
			if cache != nil {
				cache[listed.ID] = current
			}
		}
		files[i] = current
	}
	return files, nil
}

func sameListedRemote(listed, complete driveprovider.File) bool {
	if listed.ETag == "" {
		complete.ETag = ""
	}
	return sameRemote(listed, complete)
}
