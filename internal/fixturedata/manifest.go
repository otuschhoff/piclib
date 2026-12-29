package fixturedata

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
)

//go:embed manifest.json
var data []byte

type Entry struct {
	URL          string   `json:"url"`
	FallbackURLs []string `json:"fallback_urls,omitempty"`
	SHA256       string   `json:"sha256"`
	License      string   `json:"license"`
	Origin       string   `json:"origin"`
	Model        string   `json:"model"`
	Render       bool     `json:"render"`
}

func Manifest() (map[string]Entry, error) {
	var entries map[string]Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	for name, entry := range entries {
		if filepath.Base(name) != name || entry.License != "CC0-1.0" || entry.Origin == "" || len(entry.SHA256) != 64 {
			return nil, fmt.Errorf("invalid licensed fixture manifest entry %q", name)
		}
	}
	return entries, nil
}
