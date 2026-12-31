package driveprovider

import (
	"bytes"
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const (
	rateReadSliceBytes = 32 << 10
	rateMinBurstBytes  = 64 << 10
	rateMaxBurstBytes  = 512 << 10
	chunkQuantumBytes  = 256 << 10
)

// uploadLimiter enforces an aggregate bytes-per-second ceiling shared across
// all concurrent upload workers on a Client. A rate <= 0 disables throttling.
// Changes take effect live without restarting an in-flight sync run.
type uploadLimiter struct {
	bytesPerSec atomic.Int64
	mu          sync.Mutex
	tokens      float64
	last        time.Time
	wake        chan struct{}
}

func newUploadLimiter() *uploadLimiter {
	return &uploadLimiter{wake: make(chan struct{})}
}

func (l *uploadLimiter) Rate() int64 {
	if l == nil {
		return 0
	}
	return l.bytesPerSec.Load()
}

func (l *uploadLimiter) SetRate(bytesPerSec int64) {
	if l == nil {
		return
	}
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	l.bytesPerSec.Store(bytesPerSec)
	l.mu.Lock()
	if bytesPerSec > 0 {
		burst := limiterBurst(bytesPerSec)
		if l.tokens > burst {
			l.tokens = burst
		}
		l.last = time.Now()
	}
	close(l.wake)
	l.wake = make(chan struct{})
	l.mu.Unlock()
}

func limiterBurst(rate int64) float64 {
	b := float64(rate) / 2
	if b < rateMinBurstBytes {
		b = rateMinBurstBytes
	}
	if b > rateMaxBurstBytes {
		b = rateMaxBurstBytes
	}
	return b
}

// effectiveChunkSize chooses a 256 KiB-aligned chunk size that stays responsive
// and safely within mediaTimeout when upload throughput is throttled.
func (l *uploadLimiter) effectiveChunkSize(defaultChunk int) int {
	rate := l.Rate()
	if rate <= 0 || rate >= 2<<20 {
		return defaultChunk
	}
	target := int(rate * 4)
	if target < chunkQuantumBytes {
		target = chunkQuantumBytes
	}
	aligned := (target / chunkQuantumBytes) * chunkQuantumBytes
	if aligned < chunkQuantumBytes {
		aligned = chunkQuantumBytes
	}
	if aligned > defaultChunk {
		return defaultChunk
	}
	return aligned
}

func (l *uploadLimiter) wait(ctx context.Context, n int) error {
	if l == nil || n <= 0 {
		return nil
	}
	for {
		rate := l.bytesPerSec.Load()
		if rate <= 0 {
			return nil
		}
		l.mu.Lock()
		now := time.Now()
		burst := limiterBurst(rate)
		if l.last.IsZero() {
			l.last = now
			l.tokens = burst
		} else {
			elapsed := now.Sub(l.last).Seconds()
			if elapsed > 0 {
				l.tokens += elapsed * float64(rate)
				if l.tokens > burst {
					l.tokens = burst
				}
				l.last = now
			}
		}
		need := float64(n)
		if l.tokens >= need {
			l.tokens -= need
			l.mu.Unlock()
			return nil
		}
		deficit := need - l.tokens
		waitDur := time.Duration(deficit / float64(rate) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		wake := l.wake
		l.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// limitedReadSeeker wraps a byte slice with live token-bucket throttling while
// preserving io.ReadSeeker and ContentLength() for HTTP retries and fixed-length PUTs.
type limitedReadSeeker struct {
	ctx     context.Context
	reader  *bytes.Reader
	size    int64
	limiter *uploadLimiter
}

func newLimitedReadSeeker(ctx context.Context, data []byte, limiter *uploadLimiter) *limitedReadSeeker {
	return &limitedReadSeeker{
		ctx:     ctx,
		reader:  bytes.NewReader(data),
		size:    int64(len(data)),
		limiter: limiter,
	}
}

func (r *limitedReadSeeker) ContentLength() int64 { return r.size }

func (r *limitedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return r.reader.Seek(offset, whence)
}

func (r *limitedReadSeeker) Read(p []byte) (int, error) {
	if r.limiter == nil || r.limiter.Rate() <= 0 {
		return r.reader.Read(p)
	}
	if len(p) > rateReadSliceBytes {
		p = p[:rateReadSliceBytes]
	}
	n, err := r.reader.Read(p)
	if n > 0 {
		if waitErr := r.limiter.wait(r.ctx, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

var _ io.ReadSeeker = (*limitedReadSeeker)(nil)
