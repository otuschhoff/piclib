package driveprovider

import (
	"errors"
	"io"
)

// boundedContent allocates exactly the declared payload plus one overflow byte,
// avoiding io.ReadAll's geometric growth and simultaneously live old buffers.
// The extra read detects undeclared trailing content without draining it.
func boundedContent(r io.Reader, size, maxBytes int64) ([]byte, error) {
	if size < 0 || size > maxBytes || maxBytes < 0 || maxBytes > MaxContentBytes {
		return nil, &Error{Kind: Integrity, Operation: "content-size-bound"}
	}
	data := make([]byte, int(size)+1)
	n, err := io.ReadFull(r, data)
	if int64(n) != size || (err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)) {
		return nil, &Error{Kind: Integrity, Operation: "content-length-or-read"}
	}
	return data[:n:n], nil
}
