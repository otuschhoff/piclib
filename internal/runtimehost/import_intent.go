package runtimehost

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ImportIntent struct {
	Revision string   `json:"revision"`
	Names    []string `json:"names"`
	Source   string   `json:"source"`
}

func (h *Host) RecordImportIntent(paths []string, source string) error {
	if h.scanner == nil {
		return fmt.Errorf("production import intents unavailable")
	}
	if len(paths) < 1 || len(paths) > 200 {
		return fmt.Errorf("select between 1 and 200 files for an import intent")
	}
	names := make([]string, 0, len(paths))
	for _, path := range paths {
		if !utf8.ValidString(path) || len(path) > 4096 || strings.ContainsRune(path, 0) {
			return fmt.Errorf("invalid import-intent path")
		}
		names = append(names, filepath.Base(path))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.intentRevision++
	h.importIntent = ImportIntent{strconv.FormatInt(h.intentRevision, 10), names, source}
	h.catalogChangedLocked()
	return nil
}
func (l *listener) importIntentRequest(w http.ResponseWriter, r *http.Request) {
	if !l.desktop || l.host.scanner == nil {
		problem(w, 404, "Native import intent unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Import intent query unsupported")
		return
	}
	l.host.mu.Lock()
	intent := l.host.importIntent
	l.host.mu.Unlock()
	if intent.Names == nil {
		intent.Names = []string{}
	}
	reply(w, 200, intent)
}
func (l *listener) chooseImportIntent(w http.ResponseWriter, r *http.Request) {
	if !l.desktop || l.host.scanner == nil {
		problem(w, 404, "Native chooser unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Import intent query unsupported")
		return
	}
	if !decode(w, r, &struct{}{}) {
		return
	}
	l.host.mu.Lock()
	action := l.host.actions.ChooseFiles
	l.host.mu.Unlock()
	if action == nil {
		problem(w, 409, "Native chooser unavailable")
		return
	}
	action()
	reply(w, 200, OK{true})
}

type FolderChoiceDTO struct {
	Path string `json:"path"`
}

func (l *listener) chooseFolder(w http.ResponseWriter, r *http.Request) {
	if !l.desktop || l.host.scanner == nil {
		problem(w, 404, "Native folder picker unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Folder picker query unsupported")
		return
	}
	if !decode(w, r, &struct{}{}) {
		return
	}
	l.host.mu.Lock()
	action := l.host.actions.ChooseFolder
	l.host.mu.Unlock()
	if action == nil {
		problem(w, 409, "Native folder picker unavailable")
		return
	}
	selected, err := action()
	if err != nil {
		problem(w, 409, err.Error())
		return
	}
	reply(w, 200, FolderChoiceDTO{Path: selected})
}
