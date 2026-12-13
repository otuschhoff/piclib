package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type generatedReader interface {
	Get(context.Context, string) (driveprovider.File, error)
	DownloadRevision(context.Context, driveprovider.File, int64) ([]byte, driveprovider.File, error)
}

// Only the generated-data harness may refresh a snapshot after a conflict.
// Runtime review/apply fences must not use this helper.
func readGenerated(ctx context.Context, client generatedReader, id string, max int64, out io.Writer) ([]byte, driveprovider.File, error) {
	for attempt := 0; attempt < 4; attempt++ {
		expected, err := client.Get(ctx, id)
		if err != nil {
			return nil, driveprovider.File{}, stepError("generated readback metadata", err)
		}
		data, verified, err := client.DownloadRevision(ctx, expected, max)
		if err == nil {
			return data, verified, nil
		}
		var classified *driveprovider.Error
		if !errors.As(err, &classified) || classified.Kind != driveprovider.Conflict || attempt == 3 {
			return nil, driveprovider.File{}, stepError("generated immutable readback", err)
		}
		fmt.Fprintln(out, stepError("RETRY: generated-only metadata settlement; exact revision proof remains required", err))
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, driveprovider.File{}, fmt.Errorf("generated readback cancelled")
		}
	}
	return nil, driveprovider.File{}, fmt.Errorf("generated readback bound reached")
}
