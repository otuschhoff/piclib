package drivesync

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

// listedUploadMatches checks whether a freshly listed Drive v3 object already
// satisfies all identity, parent, operation-intent and server-computed SHA-256
// proofs required by verifyOwnUpload without an extra per-file files.get call.
func listedUploadMatches(current driveprovider.File, id, intent, folder, remoteName string, expectedBytes int64, expectedWireHash string) bool {
	if current.SHA256Checksum == "" || expectedWireHash == "" {
		return false
	}
	return current.ID == id &&
		current.Name == path.Base(remoteName) &&
		current.Size == expectedBytes &&
		!current.Trashed &&
		current.DriveID == "" &&
		current.OwnedByMe &&
		len(current.Parents) == 1 && current.Parents[0] == folder &&
		current.AppProperties[driveprovider.OperationKey] == intent &&
		(current.MIMEType == "" || current.MIMEType == uploadMIME(remoteName)) &&
		strings.EqualFold(current.SHA256Checksum, expectedWireHash)
}

// Newly allocated, unpublished intent IDs have no reviewed remote baseline.
// Establish their first immutable snapshot only after server-side revision
// settlement, while proving the exact intended bytes and object identity.
// This must never be used to refresh a reviewed existing remote object.
func verifyOwnUpload(ctx context.Context, provider Provider, id, intent, folder string, f catalog.PlanningFile, bytes int64, permit func() error, wireHash ...string) (driveprovider.File, error) {
	expectedWireHash := f.SHA256
	if len(wireHash) > 0 && wireHash[0] != "" {
		expectedWireHash = wireHash[0]
	}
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
			// When Google Drive reports a server-computed SHA-256 checksum on the
			// freshly uploaded immutable object, verify it directly without
			// re-downloading the entire payload over the network.
			if current.SHA256Checksum != "" && expectedWireHash != "" {
				if !strings.EqualFold(current.SHA256Checksum, expectedWireHash) {
					return current, fmt.Errorf("own-created-readback: %w", ErrReview)
				}
				return current, nil
			}
			data, verified, readErr := downloadRemote(ctx, provider, current, MaxFileBytes)
			if readErr == nil {
				plain, isObf, deobfErr := deobfuscateBytes(data)
				if deobfErr != nil || (isObfuscatedName(path.Base(f.Path)) && !isObf) || hash(plain) != f.SHA256 || !sameRemote(verified, current) {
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
