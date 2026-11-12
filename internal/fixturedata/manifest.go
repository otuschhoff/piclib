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
	URL, SHA256, License, Origin, Model string
	Render                              bool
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
