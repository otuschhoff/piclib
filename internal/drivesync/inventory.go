package drivesync

import (
	"context"
	"errors"
	"sync"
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
	var toFetch []int
	for i, listed := range files {
		if listed.ETag != "" || listed.HeadRevisionID == "" {
			continue
		}
		// Drive v3 List already returns immutable SHA256Checksum + HeadRevisionID
		// for regular photo files; avoid firing 2 extra HTTP requests (v3 Get +
		// v2 ETag) per already-synced file on large libraries. Manifest files
		// still bind ETag eagerly; Trash/Rename bind ETag lazily on mutation.
		if listed.SHA256Checksum != "" && !isManifest(listed.Name) {
			continue
		}
		if current, ok := cache[listed.ID]; ok && sameListedRemote(listed, current) {
			files[i] = current
			continue
		}
		toFetch = append(toFetch, i)
	}
	if len(toFetch) == 0 {
		return files, nil
	}
	workers := 4
	if len(toFetch) < workers {
		workers = len(toFetch)
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	idxCh := make(chan int)
	var mu sync.Mutex
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idxCh {
				if workCtx.Err() != nil {
					return
				}
				listed := files[i]
				current, getErr := p.Get(workCtx, listed.ID)
				if getErr != nil {
					errOnce.Do(func() { firstErr = getErr; cancel() })
					return
				}
				if !sameListedRemote(listed, current) {
					errOnce.Do(func() {
						firstErr = &driveprovider.Error{Kind: driveprovider.Conflict, Operation: "inventory-validator-bind"}
						cancel()
					})
					return
				}
				mu.Lock()
				files[i] = current
				if cache != nil {
					cache[listed.ID] = current
				}
				mu.Unlock()
			}
		}()
	}
	for _, i := range toFetch {
		select {
		case idxCh <- i:
		case <-workCtx.Done():
		}
		if workCtx.Err() != nil {
			break
		}
	}
	close(idxCh)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return files, nil
}

func sameListedRemote(listed, complete driveprovider.File) bool {
	if listed.ETag == "" {
		complete.ETag = ""
	}
	return sameRemote(listed, complete)
}
