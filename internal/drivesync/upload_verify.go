package drivesync

import (
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

// Newly allocated, unpublished intent IDs have no reviewed remote baseline.
// Establish their first immutable snapshot only after server-side revision
// settlement, while proving the exact intended bytes and object identity.
// This must never be used to refresh a reviewed existing remote object.
func verifyOwnUpload(ctx context.Context, provider Provider, id, intent, folder string, f catalog.PlanningFile, bytes int64, permit func() error) (driveprovider.File, error) {
	var last error
	for attempt := range 6 {
		if err := permit(); err != nil {
			return driveprovider.File{}, err
		}
		current, err := provider.Get(ctx, id)
		if err == nil {
			for _, check := range []struct {
				field string
				valid bool
			}{{"id", current.ID == id}, {"name", current.Name == path.Base(f.Path)}, {"size", current.Size == bytes}, {"trashed", !current.Trashed}, {"drive", current.DriveID == ""}, {"owner", current.OwnedByMe}, {"parents", len(current.Parents) == 1 && current.Parents[0] == folder}, {"intent", current.AppProperties[driveprovider.OperationKey] == intent}, {"mime", current.MIMEType == "" || current.MIMEType == uploadMIME(f.Path)}} {
				if !check.valid {
					return current, fmt.Errorf("own-created-%s: %w", check.field, ErrReview)
				}
			}
			data, verified, readErr := downloadRemote(ctx, provider, current, MaxFileBytes)
			if readErr == nil {
				if hash(data) != f.SHA256 || !sameRemote(verified, current) {
					return current, fmt.Errorf("own-created-readback: %w", ErrReview)
				}
				return verified, nil
			}
			err = readErr
		}
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.Conflict {
			return driveprovider.File{}, err
		}
		last = err
		if attempt == 5 {
			break
		}
		select {
		case <-ctx.Done():
			return driveprovider.File{}, ctx.Err()
		case <-time.After(time.Duration(1<<attempt) * 200 * time.Millisecond):
		}
	}
	return driveprovider.File{}, last
}
