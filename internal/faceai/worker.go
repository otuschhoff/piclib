package faceai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func Worker(ctx context.Context, dir string, input io.Reader, output io.Writer) (result error) {
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10); err != nil {
		return fmt.Errorf("cannot lower inference worker priority")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: 45, Max: 45}); err != nil {
		return fmt.Errorf("cannot bound inference CPU")
	}
	decoder := json.NewDecoder(io.LimitReader(input, 12<<20))
	decoder.DisallowUnknownFields()
	var request Request
	if err := decoder.Decode(&request); err != nil {
		return fmt.Errorf("invalid bounded inference request")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return fmt.Errorf("one inference request required")
	}
	network, err := Open(dir, request.Recognition)
	if err != nil {
		return cleanModelError(err)
	}
	defer func() { result = errors.Join(result, network.Close()) }()
	response, err := network.Analyze(ctx, request)
	if err != nil {
		return cleanModelError(err)
	}
	return json.NewEncoder(output).Encode(response)
}

type boundedOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, fmt.Errorf("inference IPC output budget exceeded")
	}
	return b.Buffer.Write(p)
}

type Process struct {
	Executable string
	Directory  string
}

func (p Process) Analyze(ctx context.Context, request Request) (Response, error) {
	var result Response
	if len(request.JPEG) > 8<<20 {
		return result, fmt.Errorf("inference input budget exceeded")
	}
	if err := Verify(p.Directory, request.Recognition); err != nil {
		return result, err
	}
	data, err := json.Marshal(request)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	executable := p.Executable
	if executable == "" {
		executable, err = os.Executable()
		if err != nil {
			return result, err
		}
	}
	command := exec.CommandContext(ctx, executable, "--internal-face-worker", p.Directory)
	command.Env = []string{"PATH=/usr/bin:/bin", "GOMAXPROCS=1"}
	command.Stdin = bytes.NewReader(data)
	out := &boundedOutput{limit: 2 << 20}
	command.Stdout = out
	// Native diagnostics can contain paths; the parent returns only categorical errors.
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("cannot start isolated inference worker")
	}
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	monitorDone := make(chan error, 1)
	go func() { monitorDone <- monitorRSS(monitorCtx, command.Process, cancel) }()
	runErr := command.Wait()
	stopMonitor()
	if err := <-monitorDone; err != nil {
		return result, err
	}
	if err := runErr; err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("isolated inference worker failed")
	}
	if usage, ok := command.ProcessState.SysUsage().(*syscall.Rusage); ok && usage.Maxrss > 1024*1024*1024 {
		return result, fmt.Errorf("inference memory budget exceeded")
	}
	decoder := json.NewDecoder(bytes.NewReader(out.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, fmt.Errorf("invalid inference response")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Response{}, fmt.Errorf("invalid inference response tail")
	}
	if result.Width < 1 || result.Height < 1 || result.Width > 1350 || result.Height > 1350 || len(result.Faces) > MaxFaces {
		return Response{}, fmt.Errorf("inference response budget exceeded")
	}
	for _, face := range result.Faces {
		if err := face.Region.Validate(); err != nil {
			return Response{}, err
		}
		if !finite(face.Confidence) || face.Confidence < DetectionThreshold || face.Confidence > 1 {
			return Response{}, fmt.Errorf("invalid detection confidence")
		}
		if request.Recognition {
			if _, err := Cosine(face.Embedding, face.Embedding); err != nil {
				return Response{}, err
			}
		} else if len(face.Embedding) != 0 {
			return Response{}, fmt.Errorf("unrequested recognition output")
		}
	}
	return result, nil
}

func monitorRSS(ctx context.Context, process *os.Process, cancel context.CancelFunc) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			// ps exposes only resource counters; no image, path or biometric data is passed.
			probe := exec.CommandContext(ctx, "/bin/ps", "-o", "rss=", "-p", strconv.Itoa(process.Pid))
			probe.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
			data, err := probe.Output()
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				if err := process.Signal(syscall.Signal(0)); err != nil {
					return nil
				}
				cancel()
				return fmt.Errorf("inference memory monitoring failed")
			}
			kb, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
			if err != nil || kb < 0 {
				cancel()
				return fmt.Errorf("invalid inference memory counter")
			}
			if kb > 1024*1024 {
				cancel()
				return fmt.Errorf("inference memory budget exceeded")
			}
		}
	}
}
