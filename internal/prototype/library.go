// Package prototype is an opt-in, memory-only grid feasibility dataset, not a catalog.
package prototype

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"

	"github.com/otuschhoff/piclib/internal/fixturedata"
)

type Photo struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Index    int    `json:"index"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Versions int    `json:"versions"`
}
type Page struct {
	Items    []Photo `json:"items"`
	Offset   int     `json:"offset"`
	Total    int     `json:"total"`
	Cursor   string  `json:"cursor"`
	Next     string  `json:"next"`
	Revision int     `json:"revision"`
}
type Info struct {
	Enabled  bool   `json:"enabled"`
	Count    int    `json:"count"`
	Album    int    `json:"album"`
	Progress int    `json:"progress"`
	Intent   string `json:"intent"`
	Smoke    bool   `json:"smoke"`
}
type Asset struct {
	Width, Height int
	Small, Large  []byte
}
type selection struct {
	ids     map[string]bool
	expires time.Time
}
type Library struct {
	mu                 sync.Mutex
	photos             []Photo
	assets             []Asset
	album              map[string]bool
	selections         map[string]*selection
	revision, progress int
	intent             string
	Smoke              bool
}

func Load(ctx context.Context, root string, count int, render func(context.Context, string) ([]byte, error)) (*Library, error) {
	if !filepath.IsAbs(root) || (count != 20_000 && count != 100_000) || render == nil {
		return nil, fmt.Errorf("prototype requires an absolute licensed fixture directory and 20000 or 100000 records")
	}
	manifest, err := fixturedata.Manifest()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(manifest))
	for name, fixture := range manifest {
		if fixture.Render {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var assets []Asset
	for _, name := range names {
		path := filepath.Join(root, name)
		verify := func() error {
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			hash := sha256.New()
			n, err := io.Copy(hash, io.LimitReader(file, 512*1024*1024+1))
			closeErr := file.Close()
			if err != nil || closeErr != nil {
				return errors.Join(err, closeErr)
			}
			if n > 512*1024*1024 || hex.EncodeToString(hash.Sum(nil)) != manifest[name].SHA256 {
				return fmt.Errorf("prototype fixture checksum mismatch: %s", name)
			}
			return nil
		}
		if err := verify(); err != nil {
			return nil, err
		}
		preview, err := render(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("prepare real fixture thumbnail %s: %w", name, err)
		}
		if err := verify(); err != nil {
			return nil, err
		}
		pixels, err := jpeg.Decode(bytes.NewReader(preview))
		if err != nil {
			return nil, err
		}
		for _, aspect := range []float64{4.0 / 3, 3.0 / 4, 3} {
			b := pixels.Bounds()
			width, height := b.Dx(), b.Dy()
			if float64(width)/float64(height) > aspect {
				width = int(float64(height) * aspect)
			} else {
				height = int(float64(width) / aspect)
			}
			crop := image.Rect((b.Dx()-width)/2, (b.Dy()-height)/2, (b.Dx()+width)/2, (b.Dy()+height)/2)
			encode := func(edge int) ([]byte, error) {
				w, h := crop.Dx(), crop.Dy()
				if w >= h {
					h, w = max(1, h*edge/w), edge
				} else {
					w, h = max(1, w*edge/h), edge
				}
				dest := image.NewNRGBA(image.Rect(0, 0, w, h))
				draw.CatmullRom.Scale(dest, dest.Bounds(), pixels, crop, draw.Src, nil)
				var output bytes.Buffer
				err := jpeg.Encode(&output, dest, &jpeg.Options{Quality: 85})
				return output.Bytes(), err
			}
			small, err := encode(320)
			if err != nil {
				return nil, err
			}
			large, err := encode(1024)
			if err != nil {
				return nil, err
			}
			assets = append(assets, Asset{Width: crop.Dx(), Height: crop.Dy(), Small: small, Large: large})
		}
	}
	return New(count, assets)
}

func New(count int, assets []Asset) (*Library, error) {
	if count < 1 || count > 100_000 || len(assets) == 0 {
		return nil, fmt.Errorf("invalid prototype dataset")
	}
	l := &Library{assets: assets, album: map[string]bool{}, selections: map[string]*selection{}}
	for i := 0; i < count; i++ {
		a := assets[i%len(assets)]
		if a.Width < 1 || a.Height < 1 || len(a.Small) == 0 || len(a.Large) == 0 {
			return nil, fmt.Errorf("invalid real thumbnail asset")
		}
		versions := 1
		if i%7 == 0 {
			versions = 3
		}
		l.photos = append(l.photos, Photo{ID: "f" + strconv.FormatInt(int64(i+1), 36), Title: fmt.Sprintf("%s study %06d", []string{"Beach", "Mountain", "City"}[i%3], i+1), Index: i, Width: a.Width, Height: a.Height, Versions: versions})
	}
	return l, nil
}

func (l *Library) Info() Info {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Info{Enabled: true, Count: len(l.photos), Album: len(l.album), Progress: l.progress, Intent: l.intent, Smoke: l.Smoke}
}

func (l *Library) matches(q, scope string) ([]int, error) {
	if len(q) > 200 || (scope != "all" && scope != "album") {
		return nil, fmt.Errorf("invalid prototype query or scope")
	}
	q = strings.ToLower(strings.TrimSpace(q))
	result := make([]int, 0)
	for i, p := range l.photos {
		if (scope == "all" || l.album[p.ID]) && (q == "" || strings.Contains(strings.ToLower(p.Title+" "+p.ID), q)) {
			result = append(result, i)
		}
	}
	return result, nil
}

type cursor struct {
	Offset   int    `json:"offset"`
	Query    string `json:"query"`
	Scope    string `json:"scope"`
	Revision int    `json:"revision"`
}

var ErrStaleCursor = errors.New("prototype cursor revision expired")

func encodeCursor(c cursor) string {
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}

func (l *Library) Page(q, scope, token string, at int) (Page, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(token) > 1024 {
		return Page{}, fmt.Errorf("cursor too long")
	}
	if token != "" {
		var c cursor
		data, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			return Page{}, fmt.Errorf("invalid cursor")
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil || c.Query != q || c.Scope != scope || decoder.Decode(new(any)) != io.EOF {
			return Page{}, fmt.Errorf("invalid cursor or cursor belongs to a different query")
		}
		if c.Revision != l.revision {
			return Page{}, ErrStaleCursor
		}
		at = c.Offset
	}
	indexes, err := l.matches(q, scope)
	if err != nil {
		return Page{}, err
	}
	if at < 0 || at > len(indexes) {
		return Page{}, fmt.Errorf("page offset out of range")
	}
	page := Page{Items: []Photo{}, Offset: at, Total: len(indexes), Revision: l.revision, Cursor: encodeCursor(cursor{at, q, scope, l.revision})}
	for _, index := range indexes[at:min(at+200, len(indexes))] {
		page.Items = append(page.Items, l.photos[index])
	}
	if at+200 < len(indexes) {
		page.Next = encodeCursor(cursor{at + 200, q, scope, l.revision})
	}
	return page, nil
}

func (l *Library) photo(id string) (Photo, error) {
	if !strings.HasPrefix(id, "f") {
		return Photo{}, fmt.Errorf("unknown fixture ID")
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "f"), 36, 32)
	if err != nil || n < 1 || n > int64(len(l.photos)) || l.photos[n-1].ID != id {
		return Photo{}, fmt.Errorf("unknown fixture ID")
	}
	return l.photos[n-1], nil
}

func (l *Library) Image(id string, size, version int) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, err := l.photo(id)
	if err != nil {
		return nil, err
	}
	if (size != 320 && size != 1024) || version < 1 || version > p.Versions {
		return nil, fmt.Errorf("invalid derivative recipe/version")
	}
	asset := l.assets[(p.Index+version-1)%len(l.assets)]
	if size == 1024 {
		return asset.Large, nil
	}
	return asset.Small, nil
}

type Select struct {
	Op    string `json:"op"`
	From  string `json:"from"`
	To    string `json:"to"`
	Query string `json:"query"`
	Scope string `json:"scope"`
	Add   bool   `json:"add"`
}

func (l *Library) owner(key string) (*selection, error) {
	for id, s := range l.selections {
		if time.Now().After(s.expires) {
			delete(l.selections, id)
		}
	}
	s := l.selections[key]
	if s == nil {
		if len(l.selections) >= 16 {
			return nil, fmt.Errorf("prototype supports at most 16 active selection sessions")
		}
		s = &selection{ids: map[string]bool{}}
		l.selections[key] = s
	}
	s.expires = time.Now().Add(8 * time.Hour)
	return s, nil
}

func (l *Library) Select(key string, input Select) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, err := l.owner(key)
	if err != nil {
		return nil, err
	}
	switch input.Op {
	case "replace", "toggle":
		if _, err := l.photo(input.To); err != nil {
			return nil, err
		}
		if input.Op == "replace" {
			s.ids = map[string]bool{input.To: true}
		} else if s.ids[input.To] {
			delete(s.ids, input.To)
		} else {
			s.ids[input.To] = true
		}
	case "range", "all":
		indexes, err := l.matches(input.Query, input.Scope)
		if err != nil {
			return nil, err
		}
		from, to := -1, -1
		if input.Op == "all" {
			from, to = 0, len(indexes)-1
		} else {
			for i, index := range indexes {
				if l.photos[index].ID == input.From {
					from = i
				}
				if l.photos[index].ID == input.To {
					to = i
				}
			}
			if from < 0 || to < 0 {
				return nil, fmt.Errorf("range anchor is not in this query")
			}
		}
		if !input.Add {
			s.ids = map[string]bool{}
		}
		for i := min(from, to); i >= 0 && i <= max(from, to) && i < len(indexes); i++ {
			s.ids[l.photos[indexes[i]].ID] = true
		}
	case "clear":
		s.ids = map[string]bool{}
	default:
		return nil, fmt.Errorf("invalid selection operation")
	}
	ids := make([]string, 0, len(s.ids))
	for id := range s.ids {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

func (l *Library) AddAlbum(key, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, err := l.owner(key)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := l.photo(id); err != nil {
			return err
		}
		if !s.ids[id] {
			l.album[id] = true
			l.revision++
			l.intent = "1 fixture added to the memory-only Review album"
			return nil
		}
	}
	if len(s.ids) == 0 {
		return fmt.Errorf("select a fixture first")
	}
	for id := range s.ids {
		l.album[id] = true
	}
	l.revision++
	l.intent = fmt.Sprintf("%d fixtures added to the memory-only Review album", len(s.ids))
	return nil
}

func (l *Library) Files(names []string, source string) error {
	if len(names) == 0 || len(names) > 20 {
		return fmt.Errorf("choose/drop 1-20 filenames for a prototype intent")
	}
	for _, name := range names {
		if name == "" || len(name) > 200 || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") {
			return fmt.Errorf("file intent requires basenames, never paths")
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.intent = fmt.Sprintf("%s: %d filenames acknowledged; files were not read or imported", source, len(names))
	l.revision++
	return nil
}

func (l *Library) Tick() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.progress++
	l.revision++
	l.photos[0].Title = fmt.Sprintf("Beach study 000001 - revision %d", l.progress)
}
