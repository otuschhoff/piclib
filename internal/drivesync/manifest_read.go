package drivesync

import (
	"context"
	"errors"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

// Manifest authority is its immutable body hash/parent chain, not a mutable
// metadata ETag: manifests are never overwritten. Retry whole exact revision
// proofs after read-view settlement; callers still verify every parent hash and
// the approved tip hash. Reviewed payload snapshots never use this path.
func readManifestSnapshot(ctx context.Context, p Provider, listed driveprovider.File) ([]byte, driveprovider.File, error) {
	current := listed
	var last error
	for attempt := range 6 {
		data, verified, err := downloadRemote(ctx, p, current, MaxManifestBytes)
		if err == nil && sameRemote(current, verified) {
			return data, verified, nil
		}
		if err == nil {
			err = &driveprovider.Error{Kind: driveprovider.Conflict, Operation: "manifest-validator-settlement"}
		}
		var pe *driveprovider.Error
		if !errors.As(err, &pe) || pe.Kind != driveprovider.Conflict {
			return nil, current, err
		}
		last = err
		if attempt == 5 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, current, ctx.Err()
		case <-time.After(time.Duration(1<<attempt) * 200 * time.Millisecond):
		}
		current, err = p.Get(ctx, listed.ID)
		if err != nil {
			return nil, current, err
		}
		if !sameManifestLocation(current, listed) {
			return nil, current, ErrReview
		}
	}
	return nil, current, last
}

func sameManifestLocation(current, listed driveprovider.File) bool {
	current.Version, current.HeadRevisionID, current.ETag = listed.Version, listed.HeadRevisionID, listed.ETag
	current.Size, current.MD5Checksum, current.SHA256Checksum = listed.Size, listed.MD5Checksum, listed.SHA256Checksum
	return sameRemote(current, listed)
}
