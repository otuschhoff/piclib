package metadata

import (
	"context"
	"fmt"
	"io"
)

type boundedInput struct {
	ctx       context.Context
	input     io.ReaderAt
	remaining int64
	calls     int
	failure   error
}

func (r *boundedInput) ReadAt(data []byte, offset int64) (int, error) {
	total := 0
	for len(data) > 0 {
		if r.failure != nil {
			return total, r.failure
		}
		if err := r.ctx.Err(); err != nil {
			r.failure = err
			return total, err
		}
		length := min(len(data), 32<<10)
		if r.calls >= 65536 || int64(length) > r.remaining {
			r.failure = fmt.Errorf("EXIF exceeds read byte/call budget")
			return total, r.failure
		}
		r.calls++
		n, err := r.input.ReadAt(data[:length], offset)
		r.remaining -= int64(n)
		total += n
		offset += int64(n)
		data = data[n:]
		if err != nil {
			return total, err
		}
		if n != length {
			return total, io.ErrUnexpectedEOF
		}
	}
	return total, nil
}
