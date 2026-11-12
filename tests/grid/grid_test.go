//go:build grid

package grid_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"piclib/internal/runtimehost"
	"piclib/internal/testutil"
)

func TestRenderedGridDecision(t *testing.T) {
	fixtures := os.Getenv("PICLIB_NATIVE_FIXTURES")
	native := os.Getenv("PICLIB_NATIVE_DIR")
	if fixtures == "" || native == "" {
		t.Fatal("grid gate requires explicit licensed fixtures and native tools")
	}
	for _, count := range []int{20_000, 100_000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			process := testutil.StartRuntime(t, "--mode=desktop", "--prototype-fixtures="+fixtures, "--native-dir="+native, fmt.Sprintf("--prototype-count=%d", count), "--grid-smoke-test")
			process.WaitFor(t, "PICLIB_GRID_REPORT ")
			process.Wait(t)
			text := strings.SplitN(process.Output(), "PICLIB_GRID_REPORT ", 2)[1]
			var report runtimehost.GridReport
			if err := json.Unmarshal([]byte(strings.SplitN(text, "\n", 2)[0]), &report); err != nil {
				t.Fatal(err)
			}
			if err := report.Validate(count); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(process.Output(), "ERROR") {
				t.Fatal(process.Output())
			}
			t.Logf("actual native WebKit: %+v", report)
		})
	}
}
