//go:build !darwin

package source

import (
	"context"
	"errors"
)

var ErrCloneUnsupported = errors.New("source: copy-on-write clone deduplication is not supported on this platform")

func (targetRoot Root) CloneDeduplicate(
	_ context.Context,
	_ Root,
	_ string,
	_ Signature,
	_ string,
	_ Signature,
	_, _ string,
	_ func() error,
) (Signature, error) {
	return Signature{}, ErrCloneUnsupported
}
