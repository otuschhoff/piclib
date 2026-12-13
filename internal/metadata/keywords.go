package metadata

import (
	"context"
	"encoding/json"
	"io"

	"github.com/otuschhoff/piclib/internal/metasync"
)

// Inspect the existing bounded JPEG container, including legal XMP packets
// after compressed scans, through the Reader's shared byte/time budget.
func jpegKeywords(ctx context.Context, input io.ReaderAt, size int64) (json.RawMessage, error) {
	var magic [2]byte
	if _, err := input.ReadAt(magic[:], 0); err != nil {
		return nil, err
	}
	if magic != [2]byte{0xff, 0xd8} {
		return nil, nil
	}
	report, err := metasync.InspectJPEG(ctx, io.NewSectionReader(input, 0, size))
	if err != nil {
		return nil, err
	}
	if report.Metadata.Tags == nil {
		return nil, nil
	}
	return json.Marshal(*report.Metadata.Tags)
}
