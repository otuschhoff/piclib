//go:build statisticsbrowser

package statistics_test

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/otuschhoff/piclib"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func isolatedDesktop(t *testing.T) (*runtimehost.Host, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := catalog.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	assets, err := piclib.Frontend()
	if err != nil {
		t.Fatal(err)
	}
	host := runtimehost.New(assets, root, "127.0.0.1:0", false)
	host.SetCatalog(store)
	entry, err := host.StartDesktop()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := host.Close(); err != nil {
			t.Error(err)
		}
	})
	return host, entry
}

func TestRealBrowserDesktopSharing(t *testing.T) {
	host, entry := isolatedDesktop(t)
	base, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	base.Fragment = ""
	fixture, err := json.Marshal(map[string]any{
		"scenario": "sharing", "url": base.String(), "desktopURL": entry,
		"sharingPort":        sharingTestPort(t),
		"navigationAccounts": []browserAccount{{Role: "owner"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "sharing.json")
	if err := os.WriteFile(file, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	runBrowser(t, "sharing", file)
	if host.State(true).Browser.Running {
		t.Fatal("browser acceptance left sharing running")
	}
}

func sharingTestPort(t *testing.T) int {
	t.Helper()
	// Avoid ephemeral source ports that Chrome could occupy before sharing starts.
	for range 20 {
		port := 20000 + rand.IntN(12000)
		first, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				continue
			}
			t.Fatal(err)
		}
		second, listenErr := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port+1))
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
		if listenErr != nil {
			if errors.Is(listenErr, syscall.EADDRINUSE) {
				continue
			}
			t.Fatal(listenErr)
		}
		if err := second.Close(); err != nil {
			t.Fatal(err)
		}
		return port
	}
	t.Fatal("could not find an isolated adjacent loopback port pair")
	return 0
}
