package runtimehost

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const sidebarAppearanceFile = "sidebar-appearance.json"

type sidebarAppearance struct {
	Size    int  `json:"size"`
	Spacing *int `json:"spacing"`
}

func (a sidebarAppearance) valid() bool {
	validSize := a.Size == 26 || a.Size == 32 || a.Size == 44
	return validSize && a.Spacing != nil && (*a.Spacing == 0 || *a.Spacing == 2 || *a.Spacing == 6)
}

func (l *listener) sidebarAppearanceRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		data, err := os.ReadFile(filepath.Join(l.host.root, sidebarAppearanceFile))
		if errors.Is(err, os.ErrNotExist) {
			spacing := 2
			reply(w, 200, sidebarAppearance{Size: 32, Spacing: &spacing})
			return
		}
		var saved sidebarAppearance
		if err != nil || json.Unmarshal(data, &saved) != nil || !saved.valid() {
			problem(w, 500, "Could not read desktop sidebar settings")
			return
		}
		reply(w, 200, saved)
		return
	}
	var input sidebarAppearance
	if !decode(w, r, &input) {
		return
	}
	if !input.valid() {
		problem(w, 400, "Invalid sidebar item size or spacing")
		return
	}
	data, err := json.Marshal(input)
	if err != nil || writeRuntimeFile(l.host.root, sidebarAppearanceFile, data) != nil {
		problem(w, 500, "Could not save desktop sidebar settings")
		return
	}
	reply(w, 200, input)
}
