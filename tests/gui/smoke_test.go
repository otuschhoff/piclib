//go:build gui

package gui_test

import (
	"net"
	"os"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRenderedFrontend(t *testing.T) {
	for _, mode := range []string{"desktop", "combined"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"--mode=desktop", "--smoke-test"}
			if mode == "combined" {
				args = append(args, "--serve")
			}
			process := testutil.StartRuntime(t, args...)
			process.WaitFor(t, "PICLIB_GUI_READY\n")
			process.WaitFor(t, "PICLIB_GUI_KEEP_RUNNING\n")
			client := testutil.PairRuntime(t, process.Access(t))
			if client.State(t).Checks != 1 {
				t.Fatalf("browser did not observe the native client's shared-service check\n%s", process.Output())
			}
			client.Request(t, "POST", "/api/v1/desktop/quit", `{}`, 404).Body.Close()
			client.Probe(t)
			process.Wait(t)
			if !strings.Contains(process.Output(), "PICLIB_GUI_COMPLETE\n") {
				t.Fatalf("native client did not finish listener restart and explicit quit\n%s", process.Output())
			}
			if strings.Contains(process.Output(), "ERROR") {
				t.Fatalf("GUI smoke reported an error\n%s", process.Output())
			}
		})
	}
}

func TestMissingArtifactIsNotSuccess(t *testing.T) {
	if os.Getenv("PICLIB_TEST_BINARY") == "" {
		t.Fatal("GUI suite requires PICLIB_TEST_BINARY, never silently skips a missing artifact")
	}
}

func TestCombinedBindFailureKeepsDesktopAndHandlesSignal(t *testing.T) {
	socket, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	process := testutil.StartRuntime(t, "--mode=desktop", "--serve", "--listen="+socket.Addr().String())
	process.WaitFor(t, "desktop frontend ready")
	if !strings.Contains(process.Output(), "desktop will continue") {
		t.Fatalf("combined bind error was not surfaced\n%s", process.Output())
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
}
