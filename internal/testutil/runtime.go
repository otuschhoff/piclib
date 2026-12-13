package testutil

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
)

type processOutput struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *processOutput) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(data)
}

func (b *processOutput) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

type RuntimeProcess struct {
	Library string
	cmd     *exec.Cmd
	output  processOutput
	done    chan struct{}
	err     error
}

func StartRuntime(t testing.TB, args ...string) *RuntimeProcess {
	t.Helper()
	return StartRuntimeAt(t, filepath.Join(t.TempDir(), "library"), args...)
}

// StartRuntimeFor gives long-running transport scenarios an explicit process budget.
func StartRuntimeFor(t testing.TB, lifetime time.Duration, args ...string) *RuntimeProcess {
	t.Helper()
	return startRuntimeAt(t, filepath.Join(t.TempDir(), "library"), lifetime, args...)
}

// StartRuntimeAt runs the production executable against an isolated, preseeded catalog.
func StartRuntimeAt(t testing.TB, library string, args ...string) *RuntimeProcess {
	t.Helper()
	return startRuntimeAt(t, library, 60*time.Second, args...)
}

func startRuntimeAt(t testing.TB, library string, lifetime time.Duration, args ...string) *RuntimeProcess {
	t.Helper()
	if !filepath.IsAbs(library) {
		t.Fatal("runtime test library must be absolute")
	}
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("PICLIB_TEST_BINARY must identify the freshly built executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), lifetime)
	p := &RuntimeProcess{Library: library, done: make(chan struct{})}
	p.cmd = exec.CommandContext(ctx, binary, append([]string{"--library=" + p.Library, "--listen=127.0.0.1:0"}, args...)...)
	p.cmd.Stdout, p.cmd.Stderr = &p.output, &p.output
	p.cmd.Env = os.Environ()
	for _, arg := range args {
		if arg == "--server" || arg == "--mode=server" {
			p.cmd.Env = append(p.cmd.Env, "DISPLAY=", "WAYLAND_DISPLAY=")
		}
	}
	if err := p.cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		cancel()
		<-p.done
	})
	return p
}

// PID identifies the owned child process for resource sampling.
func (p *RuntimeProcess) PID() int { return p.cmd.Process.Pid }

func (p *RuntimeProcess) Output() string { return p.output.text() }

func (p *RuntimeProcess) WaitFor(t testing.TB, marker string) {
	t.Helper()
	deadline := time.NewTimer(40 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if strings.Contains(p.Output(), marker) {
			return
		}
		select {
		case <-p.done:
			t.Fatalf("runtime exited before %q: %v\n%s", marker, p.err, p.Output())
		case <-deadline.C:
			t.Fatalf("runtime did not report %q\n%s", marker, p.Output())
		case <-ticker.C:
		}
	}
}

func (p *RuntimeProcess) Access(t testing.TB) runtimehost.Access {
	t.Helper()
	path := filepath.Join(p.Library, "browser-access.json")
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			var access runtimehost.Access
			if err := json.Unmarshal(data, &access); err != nil {
				t.Fatal(err)
			}
			return access
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-p.done:
			t.Fatalf("runtime exited before browser access: %v\n%s", p.err, p.Output())
		case <-deadline.C:
			t.Fatalf("browser access did not start\n%s", p.Output())
		case <-ticker.C:
		}
	}
}

func (p *RuntimeProcess) Signal(t testing.TB, signal os.Signal) {
	t.Helper()
	if err := p.cmd.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
}

func (p *RuntimeProcess) Wait(t testing.TB) {
	t.Helper()
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("runtime failed: %v\n%s", p.err, p.Output())
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("runtime failed to stop\n%s", p.Output())
	}
}

type RuntimeClient struct {
	URL     string
	HTTP    *http.Client
	Session runtimehost.Session
}

func PairRuntime(t testing.TB, access runtimehost.Access) *RuntimeClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &RuntimeClient{URL: access.URL, HTTP: &http.Client{Jar: jar, Timeout: 5 * time.Second}}
	data, err := json.Marshal(map[string]string{"code": access.Code})
	if err != nil {
		t.Fatal(err)
	}
	c.Request(t, "POST", "/api/v1/session/login", string(data), 200).Body.Close()
	response := c.Request(t, "GET", "/api/v1/session", "", 200)
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&c.Session); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *RuntimeClient) Request(t testing.TB, method, path, body string, status int) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, c.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", c.URL)
	if method == "POST" {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Piclib-CSRF", c.Session.CSRF)
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("%s %s: %s: %s", method, path, response.Status, data)
	}
	return response
}

func (c *RuntimeClient) State(t testing.TB) runtimehost.State {
	t.Helper()
	response := c.Request(t, "GET", "/api/v1/state", "", 200)
	defer response.Body.Close()
	var state runtimehost.State
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func (c *RuntimeClient) Probe(t testing.TB) {
	t.Helper()
	c.Request(t, "POST", "/api/v1/probe", `{}`, 200).Body.Close()
}
