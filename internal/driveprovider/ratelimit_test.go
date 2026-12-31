package driveprovider

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

func TestUploadLimiterUnlimitedHasZeroDelay(t *testing.T) {
	t.Parallel()
	l := newUploadLimiter()
	data := bytes.Repeat([]byte{0x5a}, 512<<10)
	r := newLimitedReadSeeker(context.Background(), data, l)
	if r.ContentLength() != int64(len(data)) {
		t.Fatalf("ContentLength = %d, want %d", r.ContentLength(), len(data))
	}
	start := time.Now()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("payload corrupted")
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Fatalf("unlimited read unexpectedly slow: %v", time.Since(start))
	}
	if chunk := l.effectiveChunkSize(UploadChunkBytes); chunk != UploadChunkBytes {
		t.Fatalf("unlimited chunk = %d, want %d", chunk, UploadChunkBytes)
	}
}

func TestUploadLimiterThrottlesAndRespondsToLiveUnblock(t *testing.T) {
	t.Parallel()
	l := newUploadLimiter()
	// 512 KiB/s -> burst is 256 KiB; reading 384 KiB should pause ~250ms.
	l.SetRate(512 << 10)
	data := bytes.Repeat([]byte{0x33}, 384<<10)
	r := newLimitedReadSeeker(context.Background(), data, l)
	start := time.Now()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if !bytes.Equal(got, data) {
		t.Fatal("throttled payload corrupted")
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("expected throttled read to take >=150ms, took %v", elapsed)
	}

	// Verify effectiveChunkSize scales cleanly at low rates (256 KiB quantum).
	l.SetRate(256 << 10)
	if chunk := l.effectiveChunkSize(UploadChunkBytes); chunk != 1<<20 || chunk%(256<<10) != 0 {
		t.Fatalf("256 KiB/s chunk = %d, want 1 MiB", chunk)
	}

	// Verify live SetRate(0) immediately wakes a blocked reader.
	l.SetRate(64 << 10)
	big := bytes.Repeat([]byte{0x77}, 512<<10)
	r2 := newLimitedReadSeeker(context.Background(), big, l)
	go func() {
		time.Sleep(60 * time.Millisecond)
		l.SetRate(0)
	}()
	start2 := time.Now()
	got2, err := io.ReadAll(r2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got2, big) {
		t.Fatal("unblocked payload corrupted")
	}
	if time.Since(start2) > 500*time.Millisecond {
		t.Fatalf("live SetRate(0) did not promptly unblock reader: %v", time.Since(start2))
	}
}
