package metadata

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

type cancelAfterRead struct {
	input  io.ReaderAt
	cancel context.CancelFunc
	calls  int
}

func (r *cancelAfterRead) ReadAt(data []byte, offset int64) (int, error) {
	r.calls++
	n, err := r.input.ReadAt(data, offset)
	r.cancel()
	return n, err
}

func TestEXIFContextAndReadBudget(t *testing.T) {
	file := sourceFile(t, orientationTIFF(binary.LittleEndian, 6))
	for _, reader := range []Reader{{MaxReadBytes: 1}, {Timeout: -1}, {MaxReadBytes: (32 << 20) + 1}} {
		result, err := reader.ReadFile(context.Background(), file)
		if err == nil || result.Tags != nil {
			t.Fatalf("invalid/budget-limited operation returned metadata: %+v %v", result, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Reader{}).ReadFile(ctx, file); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	if _, err := (Reader{Timeout: time.Nanosecond}).ReadFile(context.Background(), file); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost deadline: %v", err)
	}
	result, err := (Reader{}).ReadFile(context.Background(), file)
	if err != nil || result.Orientation != 6 {
		t.Fatalf("metadata did not recover: %+v %v", result, err)
	}
}

func TestEXIFReadsAreChunkedAndCooperativelyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source := &cancelAfterRead{input: bytes.NewReader(make([]byte, 64<<10)), cancel: cancel}
	input := &boundedInput{ctx: ctx, input: source, remaining: 32 << 20}
	n, err := input.ReadAt(make([]byte, 64<<10), 0)
	if n != 32<<10 || source.calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("unbounded/noncancellable read: %d bytes %d calls %v", n, source.calls, err)
	}
}

func TestEXIFThumbnailAllocationIsValidatedBeforeMaterializing(t *testing.T) {
	data := append(orientationTIFF(binary.LittleEndian), orientationTIFF(binary.LittleEndian, 1, 1)[8:]...)
	binary.LittleEndian.PutUint32(data[10:], 14)
	binary.LittleEndian.PutUint16(data[16:], 0x0201)
	binary.LittleEndian.PutUint16(data[18:], 4)
	binary.LittleEndian.PutUint32(data[24:], 8)
	binary.LittleEndian.PutUint16(data[28:], 0x0202)
	binary.LittleEndian.PutUint16(data[30:], 4)
	binary.LittleEndian.PutUint32(data[36:], 0xffffffff)
	if result, err := (Reader{}).ReadFile(context.Background(), sourceFile(t, data)); err == nil || result.Tags != nil {
		t.Fatalf("unbounded thumbnail accepted: %+v %v", result, err)
	}
}
