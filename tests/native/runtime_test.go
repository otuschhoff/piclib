//go:build integration

package native_test

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestSameExecutableServerWithoutDesktop(t *testing.T) {
	for _, mode := range []string{"--server", "--mode=server"} {
		t.Run(mode, func(t *testing.T) {
			process := testutil.StartRuntime(t, mode)
			client := testutil.PairRuntime(t, process.Access(t))
			if client.Session.Role != "browser" {
				t.Fatal("server client obtained native role")
			}
			res := client.Request(t, http.MethodGet, "/", "", 200)
			res.Body.Close()
			client.Probe(t)
			if client.State(t).Checks != 1 {
				t.Fatal("server did not use shared service")
			}
			stream := client.Request(t, "GET", "/api/v1/events", "", 200)
			line, err := bufio.NewReader(stream.Body).ReadString('\n')
			if err != nil || line != "event: state\n" {
				t.Fatalf("server events: %q, %v", line, err)
			}
			stream.Body.Close()
			client.Request(t, "POST", "/api/v1/desktop/quit", `{}`, 404).Body.Close()
			process.Signal(t, syscall.SIGTERM)
			process.Wait(t)
			if strings.Contains(process.Output(), "initializing native desktop host") {
				t.Fatal("server initialized the native host")
			}
			if _, err := os.Stat(filepath.Join(process.Library, "browser-access.json")); !os.IsNotExist(err) {
				t.Fatalf("graceful shutdown left owner code: %v", err)
			}
		})
	}
}

func TestSecondProcessCannotOpenLibrary(t *testing.T) {
	process := testutil.StartRuntime(t, "--server")
	process.Access(t)
	cmd := exec.Command(os.Getenv("PICLIB_TEST_BINARY"), "--server", "--listen=127.0.0.1:0", "--library="+process.Library)
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "already open by another process") {
		t.Fatalf("second writer was not rejected: %v\n%s", err, output)
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	lock, err := runtimehost.LockLibrary(process.Library)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestServerBindFailureAndInformationalOptions(t *testing.T) {
	socket, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	root := filepath.Join(t.TempDir(), "library")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("PICLIB_TEST_BINARY"), "--server", "--listen="+socket.Addr().String(), "--library="+root)
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), socket.Addr().String()) || strings.Contains(string(output), "initializing native desktop host") {
		t.Fatalf("bad server bind failure: %v\n%s", err, output)
	}
	for _, option := range []string{"--help", "--version"} {
		untouched := filepath.Join(t.TempDir(), "must-not-exist")
		output, err := exec.CommandContext(ctx, os.Getenv("PICLIB_TEST_BINARY"), option, "--library="+untouched).CombinedOutput()
		if err != nil || len(output) == 0 {
			t.Fatalf("%s: %v, %s", option, err, output)
		}
		if _, err := os.Stat(untouched); !os.IsNotExist(err) {
			t.Fatalf("%s touched the library: %v", option, err)
		}
	}
}
