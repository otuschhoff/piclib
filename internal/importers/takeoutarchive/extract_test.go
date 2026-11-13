package takeoutarchive

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

type fixture struct {
	name   string
	data   string
	mode   os.FileMode
	method uint16
	extra  []byte
}

func makeZIP(t *testing.T, entries ...fixture) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, entry := range entries {
		h := &zip.FileHeader{Name: entry.name, Method: entry.method, Extra: entry.extra}
		if entry.mode != 0 {
			h.SetMode(entry.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func part(number int, data []byte) Part {
	return Part{Number: number, Name: fmt.Sprintf("takeout-%03d.zip", number), Reader: bytes.NewReader(data), Size: int64(len(data))}
}

var stageCounter atomic.Uint64

// Keep all test filesystem operations inside this package's working directory.
func stage(t *testing.T) (*os.Root, string) {
	t.Helper()
	name := fmt.Sprintf(".test-stage-%d-%d", os.Getpid(), stageCounter.Add(1))
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		os.RemoveAll(name)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		root.Close()
		if err := os.RemoveAll(name); err != nil {
			t.Error(err)
		}
	})
	return root, name
}

func assertFailed(t *testing.T, report Report, err error, want error) {
	t.Helper()
	if err == nil || want != nil && !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if !reflect.DeepEqual(report, Report{}) {
		t.Fatalf("failure returned nonzero report: %+v", report)
	}
}

func assertEmpty(t *testing.T, root *os.Root) {
	t.Helper()
	f, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil || len(names) != 0 {
		t.Fatalf("preflight wrote files: %v, %v", names, err)
	}
}

func TestMultipartDeterministicEvidence(t *testing.T) {
	a := makeZIP(t,
		fixture{name: "Takeout/", mode: os.ModeDir | 0755},
		fixture{name: "Takeout/a.jpg", data: "photo", method: zip.Deflate},
	)
	b := makeZIP(t,
		fixture{name: "Takeout/", mode: os.ModeDir | 0755},
		fixture{name: "Takeout/b.json", data: "{}"},
		fixture{name: "empty"},
	)
	parts := []Part{part(2, b), part(1, a)}
	root, _ := stage(t)
	report, err := Extract(context.Background(), root, 2, parts, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Complete || report.ExpectedParts != 2 || len(report.Parts) != 2 ||
		len(report.Entries) != 4 || report.ExpandedBytes != 7 {
		t.Fatalf("unexpected report: %+v", report)
	}
	for _, p := range report.Parts {
		data := a
		if p.Number == 2 {
			data = b
		}
		sum := sha256.Sum256(data)
		if p.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatal("incorrect source evidence")
		}
	}
	for _, e := range report.Entries {
		data := []byte{}
		if !e.Directory {
			data, err = root.ReadFile(e.Path)
			if err != nil {
				t.Fatal(err)
			}
		}
		sum := sha256.Sum256(data)
		if e.Size != uint64(len(data)) || e.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("incorrect file evidence: %+v", e)
		}
		info, err := root.Stat(e.Path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if e.Directory {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s permissions %o", e.Path, info.Mode().Perm())
		}
	}
	root2, _ := stage(t)
	reversed := []Part{parts[1], parts[0]}
	second, err := Extract(context.Background(), root2, 2, reversed, DefaultLimits())
	if err != nil || !reflect.DeepEqual(report, second) {
		t.Fatalf("nondeterministic report: %+v, %v", second, err)
	}
	manifestHash := report.ManifestSHA256
	report.ManifestSHA256 = ""
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	if manifestHash != hex.EncodeToString(sum[:]) {
		t.Fatal("incorrect manifest hash")
	}
	if !bytes.Equal(a, mustReadPart(t, parts[1])) || !bytes.Equal(b, mustReadPart(t, parts[0])) {
		t.Fatal("source changed")
	}
}

func mustReadPart(t *testing.T, p Part) []byte {
	t.Helper()
	data := make([]byte, p.Size)
	if _, err := p.Reader.ReadAt(data, 0); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDeclaredParts(t *testing.T) {
	data := makeZIP(t, fixture{name: "ok", data: "x"})
	one, two := part(1, data), part(2, data)
	cases := map[string]struct {
		expected int
		parts    []Part
	}{
		"missing":        {2, []Part{one}},
		"extra":          {1, []Part{one, two}},
		"duplicate":      {2, []Part{one, one}},
		"gap":            {1, []Part{two}},
		"zero count":     {0, nil},
		"negative count": {-1, nil},
		"nil reader":     {1, []Part{{Number: 1, Name: "a.zip", Size: 1}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root, _ := stage(t)
			report, err := Extract(context.Background(), root, tc.expected, tc.parts, Limits{})
			assertFailed(t, report, err, ErrParts)
			assertEmpty(t, root)
		})
	}
	for _, name := range []string{"../a.zip", "/a.zip", `a\b.zip`, "a/", "a\x00.zip", "C:a.zip", ""} {
		t.Run("name "+name, func(t *testing.T) {
			root, _ := stage(t)
			p := one
			p.Name = name
			report, err := Extract(context.Background(), root, 1, []Part{p}, Limits{})
			assertFailed(t, report, err, ErrParts)
			assertEmpty(t, root)
		})
	}
	t.Run("duplicate normalized part names", func(t *testing.T) {
		root, _ := stage(t)
		two.Name = strings.ToUpper(one.Name)
		report, err := Extract(context.Background(), root, 2, []Part{one, two}, Limits{})
		assertFailed(t, report, err, ErrParts)
		assertEmpty(t, root)
	})
	for _, delta := range []int64{-1, 1, -int64(len(data))} {
		t.Run(fmt.Sprint("size ", delta), func(t *testing.T) {
			root, _ := stage(t)
			p := one
			p.Size += delta
			report, err := Extract(context.Background(), root, 1, []Part{p}, Limits{})
			assertFailed(t, report, err, nil)
			assertEmpty(t, root)
		})
	}
}

func TestUnsafeNamesAndOutsideSentinel(t *testing.T) {
	outside, parent := stage(t)
	if err := outside.WriteFile("sentinel", []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := outside.Mkdir("destination", 0700); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(filepath.Join(parent, "sentinel"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{
		"../sentinel", "../../sentinel", "/sentinel", abs, "x/../sentinel",
		"./sentinel", ".", "..", "x/./y", "x//y", "//server/x",
		`..\sentinel`, `x\y`, `C:\sentinel`, "C:sentinel", "a\x00b",
		"x/../../sentinel", "a//", "/", string([]byte{0xff, 'a'}),
	}
	for _, name := range names {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			root, err := outside.OpenRoot("destination")
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			payload := "evil"
			if strings.HasSuffix(name, "/") {
				payload = ""
			}
			data := makeZIP(t, fixture{name: name, data: payload})
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, nil)
			assertEmpty(t, root)
			got, err := outside.ReadFile("sentinel")
			if err != nil || string(got) != "unchanged" {
				t.Fatalf("outside sentinel changed: %q, %v", got, err)
			}
		})
	}
}

func TestCollisionsAcrossParts(t *testing.T) {
	cases := []struct{ a, b string }{
		{"same", "same"},
		{"Photo.jpg", "photo.jpg"},
		{"café.jpg", "cafe\u0301.jpg"},
		{"Straße", "STRASSE"},
		{"A/x", "a/y"},
		{"café/x", "cafe\u0301/y"},
		{"file", "file/child"},
		{"file/child", "file"},
		{"file", "file/"},
		{"file/", "file"},
		{"A/", "a/"},
	}
	for _, tc := range cases {
		t.Run(tc.a+" "+tc.b, func(t *testing.T) {
			for _, split := range []bool{false, true} {
				root, _ := stage(t)
				a, b := fixture{name: tc.a}, fixture{name: tc.b}
				var parts []Part
				if split {
					parts = []Part{part(1, makeZIP(t, a)), part(2, makeZIP(t, b))}
				} else {
					parts = []Part{part(1, makeZIP(t, a, b))}
				}
				report, err := Extract(context.Background(), root, len(parts), parts, Limits{})
				assertFailed(t, report, err, ErrInvalid)
				assertEmpty(t, root)
			}
		})
	}
}

func TestLinksAndSpecialEntries(t *testing.T) {
	for _, mode := range []os.FileMode{os.ModeSymlink, os.ModeNamedPipe, os.ModeSocket, os.ModeDevice, os.ModeDevice | os.ModeCharDevice} {
		t.Run(mode.String(), func(t *testing.T) {
			root, _ := stage(t)
			data := makeZIP(t, fixture{name: "link", data: "../sentinel", mode: mode | 0777})
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, ErrInvalid)
			assertEmpty(t, root)
		})
	}
	for _, id := range []uint16{0x000d, 0x756e, 1} {
		t.Run(fmt.Sprintf("extra %x", id), func(t *testing.T) {
			root, _ := stage(t)
			extra := []byte{byte(id), byte(id >> 8), 0, 0}
			data := makeZIP(t, fixture{name: "link", extra: extra})
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, ErrUnsupported)
			assertEmpty(t, root)
		})
	}
}

func TestBudgets(t *testing.T) {
	defaults := DefaultLimits()
	twoFiles := makeZIP(t, fixture{name: "a", data: "12345"}, fixture{name: "b", data: "67890"})
	tests := []struct {
		name   string
		change func(*Limits)
		data   []byte
	}{
		{"file bytes", func(l *Limits) { l.MaxFileBytes = 4 }, twoFiles},
		{"total bytes", func(l *Limits) { l.MaxExpandedBytes = 9 }, twoFiles},
		{"entries", func(l *Limits) { l.MaxEntries = 1 }, twoFiles},
		{"input bytes", func(l *Limits) { l.MaxCompressedBytes = int64(len(twoFiles) - 1) }, twoFiles},
		{"metadata", func(l *Limits) { l.MaxMetadataBytes = 46 }, twoFiles},
		{"ratio", func(l *Limits) { l.MaxCompressionRatio = 2 }, makeZIP(t, fixture{name: "bomb", data: strings.Repeat("x", 10000), method: zip.Deflate})},
		{"depth", func(l *Limits) { l.MaxDepth = 2 }, makeZIP(t, fixture{name: "a/b/c"})},
		{"implicit directories", func(l *Limits) { l.MaxDirectories = 1 }, makeZIP(t, fixture{name: "a/b/c"})},
		{"name bytes", func(l *Limits) { l.MaxPathBytes = 20 }, makeZIP(t, fixture{name: strings.Repeat("x", 21)})},
		{"component bytes", func(l *Limits) { l.MaxNameBytes = 16 }, makeZIP(t, fixture{name: strings.Repeat("x", 17)})},
		{"directory entries", func(l *Limits) { l.MaxEntries = 1 }, makeZIP(t, fixture{name: "a/"}, fixture{name: "a/"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := stage(t)
			l := defaults
			tc.change(&l)
			report, err := Extract(context.Background(), root, 1, []Part{part(1, tc.data)}, l)
			assertFailed(t, report, err, ErrLimit)
			assertEmpty(t, root)
		})
	}
	for _, aggregate := range []string{"entries", "expanded", "compressed", "metadata", "parts"} {
		t.Run("multipart "+aggregate, func(t *testing.T) {
			root, _ := stage(t)
			a, b := makeZIP(t, fixture{name: "a", data: "123"}), makeZIP(t, fixture{name: "b", data: "456"})
			l := defaults
			want := ErrLimit
			switch aggregate {
			case "entries":
				l.MaxEntries = 1
			case "expanded":
				l.MaxExpandedBytes = 5
			case "compressed":
				l.MaxCompressedBytes = int64(len(a) + len(b) - 1)
			case "metadata":
				l.MaxMetadataBytes = 93
			case "parts":
				l.MaxParts = 1
				want = ErrParts
			}
			report, err := Extract(context.Background(), root, 2, []Part{part(1, a), part(2, b)}, l)
			assertFailed(t, report, err, want)
			assertEmpty(t, root)
		})
	}
	t.Run("exact limits", func(t *testing.T) {
		root, _ := stage(t)
		l := defaults
		l.MaxParts, l.MaxEntries = 1, 2
		l.MaxFileBytes, l.MaxExpandedBytes = 5, 10
		l.MaxCompressedBytes, l.MaxCompressionRatio = int64(len(twoFiles)), 1
		_, err := Extract(context.Background(), root, 1, []Part{part(1, twoFiles)}, l)
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("overflowing limits", func(t *testing.T) {
		for _, field := range []string{"file", "expanded"} {
			root, _ := stage(t)
			l := defaults
			if field == "file" {
				l.MaxFileBytes = math.MaxUint64
			} else {
				l.MaxExpandedBytes = math.MaxUint64
			}
			report, err := Extract(context.Background(), root, 1, []Part{part(1, twoFiles)}, l)
			assertFailed(t, report, err, ErrLimit)
		}
	})
	t.Run("partial limits rejected", func(t *testing.T) {
		root, _ := stage(t)
		report, err := Extract(context.Background(), root, 1, []Part{part(1, twoFiles)}, Limits{MaxEntries: 1})
		assertFailed(t, report, err, ErrLimit)
	})
}

func centralOffset(t *testing.T, data []byte) int {
	t.Helper()
	end := len(data) - 22
	if binary.LittleEndian.Uint32(data[end:]) != 0x06054b50 {
		t.Fatal("fixture unexpectedly has comment")
	}
	return int(binary.LittleEndian.Uint32(data[end+16:]))
}

func TestMalformedAndUnsupported(t *testing.T) {
	valid := makeZIP(t, fixture{name: "ok", data: "payload"})
	tests := map[string]func([]byte) []byte{
		"truncated":         func(b []byte) []byte { return b[:len(b)-1] },
		"local signature":   func(b []byte) []byte { b[0] = 0; return b },
		"central signature": func(b []byte) []byte { b[centralOffset(t, b)] = 0; return b },
		"count":             func(b []byte) []byte { binary.LittleEndian.PutUint16(b[len(b)-12:], 0); return b },
		"directory size":    func(b []byte) []byte { binary.LittleEndian.PutUint32(b[len(b)-10:], math.MaxUint32-1); return b },
		"ZIP64":             func(b []byte) []byte { binary.LittleEndian.PutUint16(b[len(b)-12:], math.MaxUint16); return b },
		"split disk":        func(b []byte) []byte { binary.LittleEndian.PutUint16(b[len(b)-18:], 1); return b },
		"encrypted":         func(b []byte) []byte { b[centralOffset(t, b)+8] |= 1; return b },
		"method":            func(b []byte) []byte { binary.LittleEndian.PutUint16(b[centralOffset(t, b)+10:], 99); return b },
		"huge expanded": func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[centralOffset(t, b)+24:], math.MaxUint32-1)
			return b
		},
		"payload offset": func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[centralOffset(t, b)+42:], math.MaxUint32-1)
			return b
		},
		"trailing junk": func(b []byte) []byte { return append(b, 1) },
		"ambiguous end in comment": func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[len(b)-2:], 23)
			b = append(b, make([]byte, 23)...)
			binary.LittleEndian.PutUint32(b[len(b)-23:], 0x06054b50)
			return b
		},
		"tar not supported": func(b []byte) []byte { return bytes.Repeat([]byte{0}, 512) },
		"short not ZIP":     func(b []byte) []byte { return []byte("not zip") },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			root, _ := stage(t)
			bad := mutate(bytes.Clone(valid))
			report, err := Extract(context.Background(), root, 2,
				[]Part{part(1, makeZIP(t, fixture{name: "first", data: "good"})), part(2, bad)}, Limits{})
			assertFailed(t, report, err, nil)
			assertEmpty(t, root)
		})
	}
}

func TestCRCAndStreamedSizeFailuresNeverComplete(t *testing.T) {
	for _, kind := range []string{"crc", "short size", "long size", "deflate corrupt"} {
		t.Run(kind, func(t *testing.T) {
			root, _ := stage(t)
			method := uint16(zip.Store)
			if kind == "deflate corrupt" {
				method = zip.Deflate
			}
			data := makeZIP(t, fixture{name: "a", data: "good"}, fixture{name: "b", data: "payload", method: method})
			zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			offset, err := zr.File[1].DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "crc", "deflate corrupt":
				data[offset] ^= 0xff
			case "short size", "long size":
				central := centralOffset(t, data)
				second := central + 46 + len("a")
				size := uint32(6)
				if kind == "long size" {
					size = 8
				}
				binary.LittleEndian.PutUint32(data[second+24:], size)
			}
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, nil)
			got, err := root.ReadFile("a")
			if err != nil || string(got) != "good" {
				t.Fatalf("expected partial stage; a = %q, %v", got, err)
			}
		})
	}
}

type hookReader struct {
	reader *bytes.Reader
	hook   func(offset int64)
}

func (r hookReader) ReadAt(p []byte, offset int64) (int, error) {
	r.hook(offset)
	return r.reader.ReadAt(p, offset)
}

func TestCancellation(t *testing.T) {
	data := makeZIP(t, fixture{name: "file", data: strings.Repeat("x", 100000)})
	for _, point := range []string{"before", "hash", "stream"} {
		t.Run(point, func(t *testing.T) {
			root, _ := stage(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := part(1, data)
			if point == "before" {
				cancel()
			} else {
				zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatal(err)
				}
				payload, err := zr.File[0].DataOffset()
				if err != nil {
					t.Fatal(err)
				}
				p.Reader = hookReader{bytes.NewReader(data), func(offset int64) {
					if point == "hash" && offset == 0 || point == "stream" && offset == payload {
						cancel()
					}
				}}
			}
			report, err := Extract(ctx, root, 1, []Part{p}, Limits{})
			assertFailed(t, report, err, context.Canceled)
			if point != "stream" {
				assertEmpty(t, root)
			}
		})
	}
}

func TestDestinationContract(t *testing.T) {
	data := makeZIP(t, fixture{name: "file", data: "new"})
	t.Run("nil", func(t *testing.T) {
		report, err := Extract(context.Background(), nil, 1, []Part{part(1, data)}, Limits{})
		assertFailed(t, report, err, ErrDestination)
	})
	for _, kind := range []string{"existing file", "existing symlink", "not private"} {
		t.Run(kind, func(t *testing.T) {
			root, name := stage(t)
			switch kind {
			case "existing file":
				if err := root.WriteFile("file", []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			case "existing symlink":
				if err := root.Symlink("../sentinel", "file"); err != nil {
					t.Fatal(err)
				}
			case "not private":
				if err := os.Chmod(name, 0755); err != nil {
					t.Fatal(err)
				}
			}
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, ErrDestination)
			if kind == "existing file" {
				got, err := root.ReadFile("file")
				if err != nil || string(got) != "old" {
					t.Fatalf("existing file overwritten: %q, %v", got, err)
				}
			}
		})
	}
}

func TestRatioArithmeticDoesNotOverflow(t *testing.T) {
	for _, tc := range []struct {
		size, compressed, ratio uint64
		want                    bool
	}{
		{0, 0, 1, false}, {1, 0, 1, true}, {10, 5, 2, false},
		{11, 5, 2, true}, {math.MaxUint64, 2, math.MaxUint64, false},
		{math.MaxUint64, math.MaxUint64, 1, false},
		{math.MaxUint64, 1, math.MaxUint64 - 1, true},
	} {
		if got := exceedsRatio(tc.size, tc.compressed, tc.ratio); got != tc.want {
			t.Fatalf("ratio(%d,%d,%d) = %v", tc.size, tc.compressed, tc.ratio, got)
		}
	}
}

func TestLocalMetadataAndDirectoryIntegrity(t *testing.T) {
	tests := map[string]func([]byte) []byte{
		"local name mismatch":   func(b []byte) []byte { b[30] = 'x'; return b },
		"local method mismatch": func(b []byte) []byte { binary.LittleEndian.PutUint16(b[8:], zip.Deflate); return b },
		"local encrypted flag":  func(b []byte) []byte { b[6] |= 1; return b },
		"local name length":     func(b []byte) []byte { binary.LittleEndian.PutUint16(b[26:], 0xffff); return b },
		"local extra length":    func(b []byte) []byte { binary.LittleEndian.PutUint16(b[28:], 0xffff); return b },
		"unknown Unix type": func(b []byte) []byte {
			central := centralOffset(t, b)
			b[central+5] = 3
			binary.LittleEndian.PutUint32(b[central+38:], 0xf000<<16)
			return b
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			root, _ := stage(t)
			data := mutate(makeZIP(t, fixture{name: "ok", data: "payload"}))
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, ErrInvalid)
			assertEmpty(t, root)
		})
	}
	for _, kind := range []string{"crc", "compressed", "expanded", "symlink"} {
		t.Run("directory "+kind, func(t *testing.T) {
			root, _ := stage(t)
			entry := fixture{name: "dir/"}
			if kind == "symlink" {
				entry.mode = os.ModeSymlink | 0777
			}
			data := makeZIP(t, entry)
			central := centralOffset(t, data)
			switch kind {
			case "crc":
				binary.LittleEndian.PutUint32(data[central+16:], 1)
				binary.LittleEndian.PutUint32(data[14:], 1)
			case "compressed":
				binary.LittleEndian.PutUint32(data[central+20:], 1)
			case "expanded":
				binary.LittleEndian.PutUint32(data[central+24:], 1)
				binary.LittleEndian.PutUint32(data[22:], 1)
			}
			report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
			assertFailed(t, report, err, ErrInvalid)
			assertEmpty(t, root)
		})
	}
	t.Run("local link extra", func(t *testing.T) {
		root, _ := stage(t)
		data := makeZIP(t, fixture{name: "ok", extra: []byte{0xfe, 0xca, 0, 0}})
		binary.LittleEndian.PutUint16(data[32:], 0x000d)
		report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
		assertFailed(t, report, err, ErrUnsupported)
		assertEmpty(t, root)
	})
	t.Run("malformed extra", func(t *testing.T) {
		root, _ := stage(t)
		data := makeZIP(t, fixture{name: "ok", extra: []byte{0xfe, 0xca, 0, 0}})
		binary.LittleEndian.PutUint16(data[34:], 0xffff)
		report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
		assertFailed(t, report, err, ErrInvalid)
		assertEmpty(t, root)
	})
}

func TestSourceChangeFailsEvidenceFence(t *testing.T) {
	root, _ := stage(t)
	data := makeZIP(t, fixture{name: "file", data: "payload"})
	binary.LittleEndian.PutUint16(data[len(data)-2:], 1)
	data = append(data, 'x')
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := zr.File[0].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	p := part(1, data)
	p.Reader = hookReader{bytes.NewReader(data), func(offset int64) {
		if offset == payload {
			data[len(data)-1] = 'y'
		}
	}}
	report, err := Extract(context.Background(), root, 1, []Part{p}, Limits{})
	assertFailed(t, report, err, ErrInvalid)
	got, err := root.ReadFile("file")
	if err != nil || string(got) != "payload" {
		t.Fatalf("unexpected staged bytes: %q, %v", got, err)
	}
}

func TestUnsupportedFormatsExplicitly(t *testing.T) {
	for _, data := range [][]byte{[]byte("not zip"), bytes.Repeat([]byte{0}, 512), []byte("\x1f\x8b" + strings.Repeat("x", 32))} {
		root, _ := stage(t)
		report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
		assertFailed(t, report, err, ErrUnsupported)
		assertEmpty(t, root)
	}
}

func TestEmptyZIPAndImplicitDirectory(t *testing.T) {
	root, _ := stage(t)
	data := makeZIP(t)
	report, err := Extract(context.Background(), root, 1, []Part{part(1, data)}, Limits{})
	if err != nil || !report.Complete || len(report.Entries) != 0 || report.ExpandedBytes != 0 {
		t.Fatalf("empty ZIP: %+v, %v", report, err)
	}
	root2, _ := stage(t)
	data = makeZIP(t, fixture{name: "a/b/file", data: "x"}, fixture{name: "a/"}, fixture{name: "a/b/"})
	report, err = Extract(context.Background(), root2, 1, []Part{part(1, data)}, Limits{})
	if err != nil || !report.Complete || len(report.Entries) != 3 {
		t.Fatalf("implicit directories: %+v, %v", report, err)
	}
}

type shortReader struct{}

func (shortReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset > 0 {
		return 0, io.EOF
	}
	return 0, nil
}

func TestBrokenReaderCannotHang(t *testing.T) {
	root, _ := stage(t)
	p := Part{Number: 1, Name: "bad.zip", Size: 100, Reader: shortReader{}}
	report, err := Extract(context.Background(), root, 1, []Part{p}, Limits{})
	assertFailed(t, report, err, io.ErrUnexpectedEOF)
	assertEmpty(t, root)
}

func TestExclusiveCreationNeverOverwrites(t *testing.T) {
	root, _ := stage(t)
	data := makeZIP(t, fixture{name: "file", data: "new"})
	p := part(1, data)
	created := false
	p.Reader = hookReader{bytes.NewReader(data), func(offset int64) {
		if offset == 0 && !created {
			created = true
			if err := root.WriteFile("file", []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}}
	report, err := Extract(context.Background(), root, 1, []Part{p}, Limits{})
	assertFailed(t, report, err, os.ErrExist)
	got, err := root.ReadFile("file")
	if err != nil || string(got) != "keep" {
		t.Fatalf("exclusive write failed: %q, %v", got, err)
	}
}

func TestStreamBudgetsIndependentlyEnforced(t *testing.T) {
	data := makeZIP(t, fixture{name: "file", data: "payload"})
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"file", "aggregate", "ratio"} {
		t.Run(kind, func(t *testing.T) {
			l := DefaultLimits()
			remaining := l.MaxExpandedBytes
			f := *zr.File[0]
			switch kind {
			case "file":
				l.MaxFileBytes = 3
			case "aggregate":
				remaining = 3
			case "ratio":
				bomb := makeZIP(t, fixture{name: "bomb", data: strings.Repeat("x", 10000), method: zip.Deflate})
				reader, err := zip.NewReader(bytes.NewReader(bomb), int64(len(bomb)))
				if err != nil {
					t.Fatal(err)
				}
				f = *reader.File[0]
				l.MaxCompressionRatio = 2
			}
			_, _, err := extractEntry(context.Background(), &f, nil, remaining, l)
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("stream budget error = %v, want ErrLimit", err)
			}
		})
	}
}
