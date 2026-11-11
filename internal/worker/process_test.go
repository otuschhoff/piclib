package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWorkerProcess(t *testing.T) {
	arg := os.Args[len(os.Args)-1]
	if !strings.HasPrefix(arg, "piclib-worker-test:") {
		return
	}
	switch strings.TrimPrefix(arg, "piclib-worker-test:") {
	case "ok":
		fmt.Print("ready")
	case "sleep":
		time.Sleep(time.Minute)
	case "overflow":
		fmt.Print(strings.Repeat("x", 1<<20))
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", 1<<20))
	case "crash":
		process, err := os.FindProcess(os.Getpid())
		if err != nil {
			os.Exit(19)
		}
		process.Kill()
		time.Sleep(time.Minute)
	case "memory":
		memory := make([]byte, 192<<20)
		for i := range memory {
			memory[i] = 127
		}
		fmt.Print(memory[100])
		time.Sleep(time.Minute)
		runtime.KeepAlive(memory)
	}
	os.Exit(0)
}

func helperArgs(mode string) []string {
	return []string{"-test.run=^TestWorkerProcess$", "--", "piclib-worker-test:" + mode}
}

func TestSupervisorIsolationAndBudgets(t *testing.T) {
	for _, mode := range []string{"overflow", "stderr", "crash", "sleep", "memory"} {
		t.Run(mode, func(t *testing.T) {
			s := New()
			if mode == "sleep" {
				s.Timeout = 100 * time.Millisecond
			}
			if mode == "memory" {
				s.Memory = 96 << 20
			}
			_, err := s.Run(context.Background(), os.Args[0], helperArgs(mode), nil, 1024)
			if err == nil {
				t.Fatal("broken or over-budget worker appeared successful")
			}
			if mode == "sleep" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("missing timeout classification: %v", err)
			}
			if mode == "memory" && !errors.Is(err, ErrMemory) {
				t.Fatalf("missing memory classification: %v", err)
			}
			if (mode == "overflow" || mode == "stderr") && !errors.Is(err, ErrOutput) {
				t.Fatalf("missing output classification: %v", err)
			}
			s.Timeout = 20 * time.Second
			data, err := s.Run(context.Background(), os.Args[0], helperArgs("ok"), nil, 1024)
			if err != nil || string(data) != "ready" {
				t.Fatalf("host did not recover after worker failure: %s %v", data, err)
			}
		})
	}
}

func TestCancellationAndQueueBounds(t *testing.T) {
	s := New()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := s.Run(ctx, os.Args[0], helperArgs("sleep"), nil, 1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("worker cancellation: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancellation acknowledgement exceeded one second")
	}
	s.slot <- struct{}{}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := s.Run(cancelled, os.Args[0], helperArgs("ok"), nil, 1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("queued cancellation: %v", err)
	}
	<-s.slot
}
