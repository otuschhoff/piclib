package runtimehost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const namedPlacesFile = "named-places.json"
const namedPlacesLimit = 200
const namedPlacesBytes = 512 << 10

// NamedPlaceCommand adds or removes an exact named coordinate preset.
type NamedPlaceCommand struct {
	Action    string   `json:"action"`
	Label     string   `json:"label"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func validNamedPlace(label string, lat, lon float64) bool {
	return validPlaceQuery(label) && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func readNamedPlaces(root string) ([]PlaceResultDTO, error) {
	file, err := os.Open(filepath.Join(root, namedPlacesFile))
	if errors.Is(err, os.ErrNotExist) {
		return []PlaceResultDTO{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open named places: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(file, namedPlacesBytes+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, fmt.Errorf("read named places: %w", err)
	}
	var places []PlaceResultDTO
	if len(data) > namedPlacesBytes || json.Unmarshal(data, &places) != nil || places == nil || len(places) > namedPlacesLimit {
		return nil, errors.New("invalid named places file")
	}
	for _, place := range places {
		if !validNamedPlace(place.Label, place.Latitude, place.Longitude) {
			return nil, errors.New("invalid saved named place")
		}
	}
	return places, nil
}

func (l *listener) namedPlacesRequest(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		problem(w, 400, "Named places do not accept query parameters")
		return
	}
	var in NamedPlaceCommand
	switch r.Method {
	case "GET":
	case "POST":
		if !decode(w, r, &in) {
			return
		}
		in.Label = strings.TrimSpace(in.Label)
		if (in.Action != "add" && in.Action != "remove") || in.Latitude == nil || in.Longitude == nil ||
			!validNamedPlace(in.Label, *in.Latitude, *in.Longitude) {
			problem(w, 400, "Provide a name and valid coordinates for the named place")
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		problem(w, 405, "Method not allowed")
		return
	}
	h := l.host
	h.namedPlacesMu.Lock()
	defer h.namedPlacesMu.Unlock()
	places, err := readNamedPlaces(h.root)
	if err != nil {
		slog.Error("read catalog named places", "error", err)
		problem(w, 500, "Could not read named places")
		return
	}
	if r.Method == "POST" {
		place := PlaceResultDTO{in.Label, *in.Latitude, *in.Longitude}
		index := slices.IndexFunc(places, func(other PlaceResultDTO) bool { return strings.EqualFold(other.Label, place.Label) })
		if in.Action == "add" {
			if index >= 0 || len(places) >= namedPlacesLimit {
				problem(w, 409, "That name is already in use or the 200-place limit has been reached")
				return
			}
			places = append(places, place)
			slices.SortFunc(places, func(a, b PlaceResultDTO) int {
				return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
			})
		} else {
			if index < 0 || places[index] != place {
				problem(w, 409, "That named place changed; refresh the list before removing it")
				return
			}
			places = slices.Delete(places, index, index+1)
		}
		if r.Context().Err() != nil {
			problem(w, 403, "The session is no longer authorized")
			return
		}
		data, err := json.Marshal(places)
		if err == nil {
			err = writeRuntimeFile(h.root, namedPlacesFile, data)
		}
		if err != nil {
			slog.Error("write catalog named places", "error", err)
			problem(w, 500, "Could not save named places")
			return
		}
	}
	reply(w, 200, PlaceSearchDTO{Results: places, Provider: "catalog"})
}
