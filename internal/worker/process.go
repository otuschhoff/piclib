package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

var (
	ErrOutput = errors.New("worker output limit exceeded")
	ErrMemory = errors.New("worker resident-memory budget exceeded")
)

type Supervisor struct {
	slot    chan struct{}
	Timeout time.Duration
	Memory  uint64
}

func New() *Supervisor {
	return &Supervisor{slot: make(chan struct{}, 1), Timeout: 20 * time.Second, Memory: 768 << 20}
}

type bounded struct {
	buffer bytes.Buffer
	limit  int
	over   atomic.Bool
}

func (b *bounded) Write(data []byte) (int, error) {
	if len(data) > b.limit-b.buffer.Len() {
		b.over.Store(true)
		return 0, ErrOutput
	}
	return b.buffer.Write(data)
}

func (b *bounded) Bytes() []byte  { return b.buffer.Bytes() }
func (b *bounded) String() string { return b.buffer.String() }

// Run starts exactly one subprocess. No shell, persistent daemon, or shared native decoder state.
func (s *Supervisor) Run(ctx context.Context, executable string, args []string, input *os.File, maxOutput int) ([]byte, error) {
	if s.Timeout <= 0 || s.Timeout > time.Minute || s.Memory == 0 || maxOutput < 1 || maxOutput > 256<<20 {
		return nil, fmt.Errorf("invalid worker resource budget")
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TZ=UTC"}
	if input != nil {
		cmd.ExtraFiles = []*os.File{input}
	}
	cmd.WaitDelay = time.Second
	output, stderr := &bounded{limit: maxOutput}, &bounded{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start native tool: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var budgetErr error
	for {
		select {
		case err := <-done:
			if output.over.Load() || stderr.over.Load() {
				budgetErr = ErrOutput
			}
			if ctx.Err() != nil {
				budgetErr = ctx.Err()
			}
			if err != nil || budgetErr != nil {
				return nil, fmt.Errorf("native tool failed: %w; stderr: %s", errors.Join(err, budgetErr), stderr.String())
			}
			return output.Bytes(), nil
		case <-ticker.C:
			if budgetErr != nil {
				continue
			}
			rss, err := residentBytes(cmd.Process.Pid)
			if output.over.Load() || stderr.over.Load() {
				budgetErr = ErrOutput
			} else if err != nil {
				// Process exit may precede Wait finishing its output-pipe copies.
				select {
				case exitErr := <-done:
					if ctx.Err() != nil || exitErr != nil {
						return nil, fmt.Errorf("native tool exited: %w; stderr: %s", errors.Join(ctx.Err(), exitErr), stderr.String())
					}
					if output.over.Load() || stderr.over.Load() {
						return nil, ErrOutput
					}
					return output.Bytes(), nil
				case <-time.After(50 * time.Millisecond):
					budgetErr = fmt.Errorf("monitor native tool memory: %w", err)
				}
			} else if rss > s.Memory {
				budgetErr = ErrMemory
			}
			if budgetErr != nil {
				if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
					budgetErr = errors.Join(budgetErr, err)
				}
			}
		}
	}
}
