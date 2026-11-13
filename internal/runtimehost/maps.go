package runtimehost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"piclib/internal/catalog"
)

var mapRequests = make(chan struct{}, 2)
var mapWaiters = make(chan struct{}, 8)
var mapHTTP = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return fmt.Errorf("provider redirects are disabled") }}
}()

type MapProviderDTO struct {
	Revision        string `json:"revision"`
	Tiles           string `json:"tiles"`
	Geocoder        string `json:"geocoder"`
	Attribution     string `json:"attribution"`
	TilesEnabled    bool   `json:"tilesEnabled"`
	GeocoderEnabled bool   `json:"geocoderEnabled"`
}
type MapProviderCommand struct {
	Revision        string `json:"revision"`
	Tiles           string `json:"tiles"`
	Geocoder        string `json:"geocoder"`
	Attribution     string `json:"attribution"`
	TilesEnabled    bool   `json:"tilesEnabled"`
	GeocoderEnabled bool   `json:"geocoderEnabled"`
	Confirmed       bool   `json:"confirmed"`
}
type GeocodeCommand struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Confirmed bool     `json:"confirmed"`
	Revision  string   `json:"revision"`
}
type GeocodeDTO struct {
	Label       string `json:"label"`
	Attribution string `json:"attribution"`
	Provider    string `json:"provider"`
	Cached      bool   `json:"cached"`
}

func validProviderTemplate(template string, placeholders []string) error {
	if len(template) > 2048 {
		return fmt.Errorf("provider URL exceeds 2048 bytes")
	}
	replaced := template
	for _, p := range placeholders {
		if !strings.Contains(template, "{"+p+"}") {
			return fmt.Errorf("provider URL is missing {%s}", p)
		}
		replaced = strings.ReplaceAll(replaced, "{"+p+"}", "0")
	}
	u, err := url.Parse(replaced)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(replaced, "{}") {
		return fmt.Errorf("provider URL must be absolute, without user information, fragments or unknown placeholders")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || (u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) {
			return fmt.Errorf("provider must use HTTPS, or HTTP on an explicitly configured loopback server")
		}
	}
	return nil
}
func (l *listener) providerDTO(p catalog.MapProvider) MapProviderDTO {
	return MapProviderDTO{strconv.FormatInt(p.Revision, 10), p.Tiles, p.Geocoder, p.Attribution, p.TilesEnabled, p.GeocoderEnabled}
}
func (l *listener) mapFetch(r *http.Request, p catalog.MapProvider, kind, address string) (string, []byte, bool, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s", p.Revision, kind, address))))
	content, data, err := l.host.store.MapCache(r.Context(), key)
	if err == nil {
		return content, data, true, nil
	}
	if !errors.Is(err, catalog.ErrNotFound) {
		return "", nil, false, err
	}
	select {
	case mapWaiters <- struct{}{}:
		defer func() { <-mapWaiters }()
	default:
		return "", nil, false, catalog.ErrBusy
	}
	select {
	case mapRequests <- struct{}{}:
		defer func() { <-mapRequests }()
	case <-ctx.Done():
		return "", nil, false, ctx.Err()
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", address, nil)
	if err != nil {
		return "", nil, false, fmt.Errorf("invalid configured provider request")
	}
	req.Header.Set("User-Agent", "Piclib/1 (explicit owner-configured map service)")
	if kind == "geocode" {
		req.Header.Set("Accept", "application/json")
	} else {
		req.Header.Set("Accept", "image/png,image/jpeg")
	}
	response, err := mapHTTP.Do(req)
	if err != nil {
		return "", nil, false, fmt.Errorf("configured map provider could not be reached; no cached response exists")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return "", nil, false, fmt.Errorf("configured map provider returned HTTP %d", response.StatusCode)
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, 524289))
	if err != nil || len(data) > 524288 {
		return "", nil, false, fmt.Errorf("provider response failed or exceeded 512 KiB")
	}
	content = strings.Split(response.Header.Get("Content-Type"), ";")[0]
	if kind == "tile" {
		if content != "image/png" && content != "image/jpeg" {
			return "", nil, false, fmt.Errorf("provider tile must be PNG or JPEG")
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || (format != "png" && format != "jpeg") || config.Width < 1 || config.Height < 1 || config.Width > 1024 || config.Height > 1024 {
			return "", nil, false, fmt.Errorf("provider tile has invalid or excessive dimensions")
		}
		if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
			return "", nil, false, fmt.Errorf("provider tile pixels could not be decoded")
		}
	} else {
		var result struct {
			Label string `json:"display_name"`
		}
		if err := json.Unmarshal(data, &result); err != nil || !utf8.ValidString(result.Label) || strings.TrimSpace(result.Label) == "" || len(result.Label) > 256 {
			return "", nil, false, fmt.Errorf("provider must return a JSON display_name of 1-256 UTF-8 bytes")
		}
		content = "application/json"
		data, err = json.Marshal(result)
		if err != nil {
			return "", nil, false, err
		}
	}
	if err := l.host.store.CacheMap(r.Context(), p.Revision, key, kind, content, data); err != nil {
		return "", nil, false, err
	}
	return content, data, false, nil
}
func (l *listener) mapProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrBusy) || errors.Is(err, catalog.ErrConflict) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		l.jobProblem(w, err)
		return
	}
	slog.Warn("configured map provider request failed", "request_id", w.Header().Get("X-Piclib-Request-ID"), "error", err)
	problemCode(w, 502, "map_provider_failed", err.Error())
}
func (l *listener) mapsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	p, err := l.host.store.MapProvider(r.Context())
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/maps/")
	if r.Method == "GET" && path == "provider" && r.URL.RawQuery == "" {
		dto := l.providerDTO(p)
		if a, ok := catalog.ContextAuthority(r.Context()); ok && a.Principal.Role != "owner" {
			dto.Tiles = ""
			dto.Geocoder = ""
		}
		reply(w, 200, dto)
		return
	}
	if r.Method == "POST" && path == "provider" && r.URL.RawQuery == "" {
		var in MapProviderCommand
		if !decode(w, r, &in) {
			return
		}
		revision, err := jobRevision(in.Revision)
		if err != nil {
			problem(w, 400, "Invalid provider revision")
			return
		}
		if (in.TilesEnabled || in.GeocoderEnabled) && (!in.Confirmed || strings.TrimSpace(in.Attribution) == "") {
			problem(w, 400, "Provider attribution and explicit disclosure consent required")
			return
		}
		for _, entry := range []struct {
			value  string
			fields []string
		}{{in.Tiles, []string{"z", "x", "y"}}, {in.Geocoder, []string{"lat", "lon"}}} {
			if entry.value != "" {
				if err := validProviderTemplate(entry.value, entry.fields); err != nil {
					problem(w, 400, err.Error())
					return
				}
			}
		}
		if in.TilesEnabled && in.Tiles == "" || in.GeocoderEnabled && in.Geocoder == "" {
			problem(w, 400, "Enabled provider needs its URL template")
			return
		}
		p = catalog.MapProvider{Revision: revision, Tiles: in.Tiles, Geocoder: in.Geocoder, Attribution: in.Attribution, TilesEnabled: in.TilesEnabled, GeocoderEnabled: in.GeocoderEnabled}
		if err := l.host.store.SetMapProvider(r.Context(), p); err != nil {
			l.organizationProblem(w, err)
			return
		}
		p.Revision++
		l.host.Invalidate()
		reply(w, 200, l.providerDTO(p))
		return
	}
	if r.Method == "GET" && path == "tile" {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) != 4 || len(q["z"]) != 1 || len(q["x"]) != 1 || len(q["y"]) != 1 || len(q["revision"]) != 1 {
			problem(w, 400, "Tile needs z,x,y,revision")
			return
		}
		z, e1 := strconv.Atoi(q.Get("z"))
		x, e2 := strconv.Atoi(q.Get("x"))
		y, e3 := strconv.Atoi(q.Get("y"))
		if e1 != nil || e2 != nil || e3 != nil || z < 0 || z > 16 || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
			problem(w, 400, "Invalid slippy-map tile")
			return
		}
		if !p.TilesEnabled || q.Get("revision") != strconv.FormatInt(p.Revision, 10) {
			problem(w, 409, "Tiles disabled or provider changed")
			return
		}
		address := strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(p.Tiles)
		content, data, cached, err := l.mapFetch(r, p, "tile", address)
		if err != nil {
			l.mapProblem(w, err)
			return
		}
		current, err := l.host.store.MapProvider(r.Context())
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		if current.Revision != p.Revision {
			problem(w, 409, "Provider changed")
			return
		}
		w.Header().Set("Content-Type", content)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Piclib-Map-Cached", strconv.FormatBool(cached))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if _, err := w.Write(data); err != nil {
			slog.Warn("write map tile", "error", err)
		}
		return
	}
	if r.Method == "POST" && path == "reverse" && r.URL.RawQuery == "" {
		var in GeocodeCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit coordinate disclosure confirmation required")
			return
		}
		if in.Latitude == nil || in.Longitude == nil {
			problem(w, 400, "Explicit latitude and longitude required")
			return
		}
		if err := (catalog.Bounds{South: *in.Latitude, North: *in.Latitude, West: *in.Longitude, East: *in.Longitude}).Validate(); err != nil {
			problem(w, 400, "Invalid coordinates")
			return
		}
		if !p.GeocoderEnabled || in.Revision != strconv.FormatInt(p.Revision, 10) {
			problem(w, 409, "Geocoding disabled or provider changed")
			return
		}
		address := strings.NewReplacer("{lat}", strconv.FormatFloat(*in.Latitude, 'f', 7, 64), "{lon}", strconv.FormatFloat(*in.Longitude, 'f', 7, 64)).Replace(p.Geocoder)
		_, data, cached, err := l.mapFetch(r, p, "geocode", address)
		if err != nil {
			l.mapProblem(w, err)
			return
		}
		current, err := l.host.store.MapProvider(r.Context())
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		if current.Revision != p.Revision {
			problem(w, 409, "Provider changed")
			return
		}
		var result struct {
			Label string `json:"display_name"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			problem(w, 500, "Invalid cached geocoding")
			return
		}
		u, err := url.Parse(address)
		if err != nil {
			problem(w, 500, "Invalid configured provider")
			return
		}
		reply(w, 200, GeocodeDTO{result.Label, p.Attribution, u.Hostname(), cached})
		return
	}
	problem(w, 404, "Map route not found")
}
