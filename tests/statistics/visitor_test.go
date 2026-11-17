//go:build statisticsbrowser

package statistics_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestRealBrowserVisitorLogin(t *testing.T) {
	host, entry := isolatedDesktop(t)
	if err := host.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	base, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	base.Fragment = ""
	fixture, err := json.Marshal(map[string]any{
		"scenario": "visitor", "url": base.String(), "desktopURL": entry,
		"visitorURL":         host.State(false).Browser.URL,
		"navigationAccounts": []browserAccount{{Role: "owner"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "visitor.json")
	if err := os.WriteFile(file, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	runBrowser(t, "visitor", file)
}
