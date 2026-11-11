//go:build gui

package gui_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRenderedFrontend(t *testing.T) {
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("PICLIB_TEST_BINARY must name the absolute path to the freshly built application; use make test-gui")
	}
	info, err := os.Stat(binary)
	if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("GUI test binary is unavailable or not executable: %q (%v)", binary, err)
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Fatal("GUI smoke requires a display; run under Xvfb or an actual desktop, not a skipped test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, binary, "--smoke-test").CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("GUI startup/shutdown exceeded deadline: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("GUI process failed: %v\n%s", err, output)
	}
	if !strings.Contains("\n"+string(output), "\nPICLIB_GUI_READY\n") {
		t.Fatalf("native window did not acknowledge a rendered Svelte frontend:\n%s", output)
	}
	t.Log("Native window rendered embedded Svelte assets, acknowledged readiness, and exited")
}
