//go:build imaging

package imaging_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestBundleContents(t *testing.T) {
	root := os.Getenv("PICLIB_NATIVE_DIR")
	tools(t)
	for _, file := range []string{
		"libraw-go-source.zip", "Piclib-source.tar.gz",
		"LICENSE.libraw-go", "COPYING.libraw-go.GPL", "THIRD_PARTY.libraw-go.md", "NOTICE.txt",
		"components.json", "LICENSE.go-exif", "LICENSE.x-text", "LICENSE.auth", "LICENSE.goldmark",
	} {
		info, err := os.Stat(filepath.Join(root, file))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatalf("incomplete distributable: %s: %v", file, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "exiftool")); !os.IsNotExist(err) {
		t.Fatal("obsolete ExifTool distribution remains in native package")
	}
	for _, name := range []string{"piclib-raw-worker", "raw_worker.cpp", "raw_worker.o", "libraw_r.a", "LibRaw-source.tar.gz", "LICENSE.LibRaw.LGPL", "LICENSE.LibRaw.CDDL", "COPYRIGHT.LibRaw"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("obsolete native RAW package component remains: %s", name)
		}
	}
	source, err := os.Open(filepath.Join(root, "Piclib-source.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	compressed, err := gzip.NewReader(source)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	archive := tar.NewReader(compressed)
	names := map[string]bool{}
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names[header.Name] = true
		if !strings.HasPrefix(header.Name, "github.com/otuschhoff/piclib/") || strings.Contains(header.Name, "node_modules/") || strings.Contains(header.Name, ".native-cache/") || strings.HasSuffix(strings.ToLower(header.Name), ".orf") || strings.HasSuffix(header.Name, "raw_worker.cpp") {
			t.Fatalf("unintended package source: %s", header.Name)
		}
	}
	for _, name := range []string{"go.mod", "go.sum", "Makefile", "assets.go", "internal/imaging/raw.go", "frontend/dist/index.html", "frontend/src/LibraryBrowser.svelte", "frontend/src/Comments.svelte", "internal/annotations/markdown.go", "internal/catalog/migrations/008_organization.sql", "native/LICENSE.goldmark", "native/NOTICE.txt"} {
		if !names["github.com/otuschhoff/piclib/"+name] {
			t.Fatalf("rebuild archive lacks %s", name)
		}
	}
}

func tools(t *testing.T) *imaging.Tools {
	t.Helper()
	tl, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func TestRealOlympusEmbeddedAndSensorDecode(t *testing.T) {
	tl := tools(t)
	for _, sample := range []struct{ file, model string }{
		{"olympus-em5.orf", "E-M5"},
	} {
		t.Run(sample.model, func(t *testing.T) {
			source := testutil.NativeFixture(t, sample.file)
			info, err := tl.Identify(context.Background(), source)
			if err != nil {
				t.Fatal(err)
			}
			if info.Model != sample.model || info.Bits < 10 || info.RawWidth < info.ActiveWidth || info.RawHeight < info.ActiveHeight {
				t.Fatalf("incorrect native identification: %+v", info)
			}
			if info.Decoder != imaging.RawModule || info.DecoderVersion != imaging.RawVersion || !info.Capabilities.Raw.Available || !info.Capabilities.Render.Available || !info.Capabilities.Preview.Available {
				t.Fatalf("missing actual libraw-go capabilities: %+v", info)
			}
			for _, force := range []bool{false, true} {
				preview, err := tl.Render(context.Background(), source, 128, force)
				if err != nil {
					t.Fatal(err)
				}
				p := preview.Provenance
				want := "embedded"
				if force {
					want = "decoded"
				}
				if p.Method != want || p.Format != "RAW" || p.Width > 128 || p.Height > 128 || max(p.Width, p.Height) != 128 {
					t.Fatalf("wrong preview path or bounds: %+v", p)
				}
				if !strings.Contains(p.Recipe, "libraw") || p.Raw.Model != sample.model ||
					preview.Metadata.Tool != metadata.GoExifModule || preview.Metadata.ToolVersion != metadata.GoExifVersion {
					t.Fatal("missing native/metadata provenance")
				}
				var metadataModel string
				if err := json.Unmarshal(preview.Metadata.Tags["IFD0:Model"], &metadataModel); err != nil || strings.TrimSpace(metadataModel) != sample.model {
					t.Fatalf("read-only go-exif extraction lost camera metadata: %q, %v", metadataModel, err)
				}
				if p.CropMappingKnown != force {
					t.Fatal("embedded preview falsely claimed an exact sensor crop mapping")
				}
				pixels, err := jpeg.Decode(bytes.NewReader(preview.JPEG))
				if err != nil || pixels.Bounds().Dx() != p.Width || pixels.Bounds().Dy() != p.Height {
					t.Fatalf("invalid actual JPEG derivative: %v", err)
				}
				variation := make(map[uint32]bool)
				for y := 0; y < p.Height; y += 31 {
					for x := 0; x < p.Width; x += 31 {
						r, g, b, _ := pixels.At(x, y).RGBA()
						variation[uint32(r/256)<<16|uint32(g/256)<<8|uint32(b/256)] = true
					}
				}
				if len(variation) < 10 {
					t.Fatal("native decoder returned a blank/placeholder image")
				}
				t.Logf("%s: %s %dx%d; active=(%d,%d %dx%d); native=%s", sample.model, p.Method, p.Width, p.Height,
					p.Raw.ActiveLeft, p.Raw.ActiveTop, p.Raw.ActiveWidth, p.Raw.ActiveHeight, p.Raw.DecoderVersion)
			}
		})
	}
}

func TestRawOrientationAndPreviewFallback(t *testing.T) {
	tl := tools(t)
	original := testutil.NativeFixture(t, "olympus-em5.orf")
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if string(data[:2]) != "II" {
		t.Fatal("fixture TIFF byte order changed")
	}
	offset := int(binary.LittleEndian.Uint32(data[4:8]))
	count := int(binary.LittleEndian.Uint16(data[offset : offset+2]))
	found := false
	for i := 0; i < count; i++ {
		entry := offset + 2 + i*12
		if binary.LittleEndian.Uint16(data[entry:]) == 0x112 {
			if binary.LittleEndian.Uint16(data[entry+2:]) != 3 || binary.LittleEndian.Uint32(data[entry+4:]) != 1 {
				t.Fatal("unexpected orientation tag shape")
			}
			binary.LittleEndian.PutUint16(data[entry+8:], 6)
			found = true
		}
	}
	if !found {
		t.Fatal("real fixture lost its orientation tag")
	}
	portrait := filepath.Join(t.TempDir(), "orientation-only-cc0-derivative.orf")
	if err := os.WriteFile(portrait, data, 0o444); err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		upright, err := tl.Render(context.Background(), original, 512, true)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := tl.Render(context.Background(), portrait, 512, force)
		if err != nil {
			t.Fatal(err)
		}
		p := preview.Provenance
		if !force {
			if p.Method != "decoded" || !strings.Contains(p.Fallback, "orientation unverified") || preview.Metadata.Orientation != 6 {
				t.Fatalf("unverified embedded orientation did not use sensor fallback: %+v", p)
			}
		}
		if p.Orientation != 6 || !p.OrientationKnown || p.Height != 512 || p.Width >= p.Height || !strings.HasPrefix(p.OrientationBasis, "libraw-go ") {
			t.Fatalf("orientation not applied exactly once: %+v", p)
		}
		a, err := jpeg.Decode(bytes.NewReader(upright.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		b, err := jpeg.Decode(bytes.NewReader(preview.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		var difference, samples int
		for y := 16; y < b.Bounds().Dy()-16; y += 17 {
			for x := 16; x < b.Bounds().Dx()-16; x += 17 {
				r1, g1, b1, _ := a.At(y, a.Bounds().Dy()-1-x).RGBA()
				r2, g2, b2, _ := b.At(x, y).RGBA()
				for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
					difference += max(d, -d)
					samples++
				}
			}
		}
		if float64(difference)/float64(samples) > 12 {
			t.Fatalf("real RAW pixels not rotated 90 degrees exactly once (mean channel error %.2f)", float64(difference)/float64(samples))
		}
	}
	background, err := tl.Render(imaging.WithBackgroundRendering(context.Background()), portrait, 512, false)
	if err != nil {
		t.Fatal(err)
	}
	if p := background.Provenance; p.Method != "decoded" || p.Orientation != 6 || !p.OrientationKnown || p.Height != 512 || p.Width >= p.Height {
		t.Fatalf("background RAW rendering lost verified rotation: %+v", p)
	}
	fallback, err := tl.Render(context.Background(), original, 4096, false)
	if err != nil {
		t.Fatal(err)
	}
	if fallback.Provenance.Method != "decoded" || fallback.Provenance.Fallback == "" {
		t.Fatalf("small embedded preview did not trigger documented sensor fallback: %+v", fallback.Provenance)
	}
}

func TestJPEGMetadataOrientationAndImmutability(t *testing.T) {
	tl := tools(t)
	for orientation := uint16(1); orientation <= 8; orientation++ {
		source := testutil.SyntheticJPEG(t, orientation)
		before, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := tl.Render(context.Background(), source, 128, false)
		if err != nil {
			t.Fatal(err)
		}
		p := preview.Provenance
		width, height := 96, 64
		if orientation >= 5 {
			width, height = height, width
		}
		if p.Format != "JPEG" || p.Width != width || p.Height != height || p.Orientation != int(orientation) || preview.Metadata.Assumed {
			t.Fatalf("JPEG orientation %d: %+v", orientation, p)
		}
		if err := testutil.VerifySHA256(source, fmt.Sprintf("%x", sha256.Sum256(before))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCorruptionCancellationAndRecovery(t *testing.T) {
	tl := tools(t)
	source := testutil.NativeFixture(t, "olympus-em5.orf")
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(t.TempDir(), "truncated.orf")
	if err := os.WriteFile(corrupt, data[:len(data)/4], 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := tl.Render(context.Background(), corrupt, 512, true); err == nil {
		t.Fatal("truncated RAW reported successful sensor decoding")
	}
	if _, err := tl.Identify(context.Background(), testutil.SyntheticJPEG(t, 1)); err == nil {
		t.Fatal("ordinary JPEG misidentified as sensor RAW")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tl.Render(cancelled, source, 512, true); err == nil {
		t.Fatal("cancelled native operation succeeded")
	}
	tl.Timeout = time.Nanosecond
	if _, err := tl.Identify(context.Background(), source); err == nil {
		t.Fatal("in-process timeout was not enforced")
	}
	tl.Timeout = 45 * time.Second
	active, stop := context.WithCancel(context.Background())
	timer := time.AfterFunc(40*time.Millisecond, stop)
	defer timer.Stop()
	defer stop()
	start := time.Now()
	_, err = tl.Render(active, source, 128, true)
	if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatalf("active sensor cancellation not acknowledged within one second: %v", err)
	}
	if _, err := tl.Render(context.Background(), source, 128, true); err != nil {
		t.Fatalf("decoder service did not recover after failure: %v", err)
	}
}

func TestPackagedCLIInspection(t *testing.T) {
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("PICLIB_TEST_BINARY required for same-host imaging CLI check")
	}
	buildInfo, err := exec.Command("go", "version", "-m", binary).CombinedOutput()
	if err != nil || !bytes.Contains(buildInfo, []byte(imaging.RawModule+"\t"+imaging.RawVersion)) {
		t.Fatalf("binary lacks pinned Go RAW backend: %v\n%s", err, buildInfo)
	}
	input, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(t.TempDir(), "standalone-piclib")
	output, err := os.OpenFile(binary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		input.Close()
		t.Fatal(err)
	}
	_, copyErr := io.Copy(output, input)
	if err := errors.Join(copyErr, input.Close(), output.Close()); err != nil {
		t.Fatal(err)
	}

	source := testutil.NativeFixture(t, "olympus-em5.orf")
	state := filepath.Join(t.TempDir(), "must-not-create-library")
	for _, force := range []bool{false, true} {
		output := filepath.Join(t.TempDir(), "preview.jpg")
		args := []string{"--inspect=" + source, "--preview-out=" + output, "--library=" + state}
		want := "embedded"
		if force {
			args, want = append(args, "--raw-decode"), "decoded"
		}
		command := exec.Command(binary, args...)
		data, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("read-only CLI failed: %v\n%s", err, data)
		}
		var report imaging.Preview
		if err := json.Unmarshal(data, &report); err != nil || report.Provenance.Method != want {
			t.Fatalf("invalid CLI report: method=%q, %v", report.Provenance.Method, err)
		}
		data, err = os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width != report.Provenance.Width || config.Height != report.Provenance.Height {
			t.Fatalf("CLI derivative does not match report: %v", err)
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("standalone inspection initialized application state")
	}
	command := exec.Command(binary, "--inspect="+source, "--preview-out="+source)
	if err := command.Run(); err == nil {
		t.Fatal("CLI overwrote an original")
	}
	for _, args := range [][]string{{"--internal-orf-worker", "decode"}, {"--internal-exif-worker"}} {
		command = exec.Command(binary, args...)
		input, err := os.Open(source)
		if err != nil {
			t.Fatal(err)
		}
		command.ExtraFiles = []*os.File{input}
		data, runErr := command.CombinedOutput()
		if err := input.Close(); err != nil {
			t.Fatal(err)
		}
		if runErr == nil || !bytes.Contains(data, []byte("flag provided but not defined")) {
			t.Fatalf("retired subprocess mode accepted or dispatched: %v %v %s", args, runErr, data)
		}
	}
	command = exec.Command(binary, "--inspect="+source, "--native-dir=/retired/backend")
	if err := command.Run(); err == nil {
		t.Fatal("retired --native-dir flag silently accepted")
	}
}

func TestLegacyORFFixturesAreExplicitlyRejected(t *testing.T) {
	tl := tools(t)
	for _, sample := range []struct{ name, code string }{
		{"olympus-c7070.orf", "raw_unsupported"}, {"olympus-ep3.orf", "raw_corrupt"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			source := testutil.NativeFixture(t, sample.name)
			_, err := tl.Identify(context.Background(), source)
			var failure *imaging.DecodeError
			if !errors.As(err, &failure) || failure.Code != sample.code || failure.Message == "" {
				t.Fatalf("unreported libraw-go identification limit: %v", err)
			}
			for _, force := range []bool{false, true} {
				preview, err := tl.Render(context.Background(), source, 128, force)
				if !errors.As(err, &failure) || failure.Code != sample.code || len(preview.JPEG) != 0 {
					t.Fatalf("unsupported ORF silently fell back to another decoder: %v", err)
				}
			}
		})
	}
}

func TestGoMetadataFailureCancellationAndRecovery(t *testing.T) {
	tl := tools(t)
	bad := filepath.Join(t.TempDir(), "malformed-metadata.tiff")
	if err := os.WriteFile(bad, []byte("II"), 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := tl.Metadata.Read(context.Background(), bad); err == nil {
		t.Fatal("malformed metadata worker appeared successful")
	}
	source := testutil.SyntheticJPEG(t, 6)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, err := tl.Metadata.Read(cancelled, source); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatalf("metadata cancellation not acknowledged within one second: %v", err)
	}
	tl.Metadata.Timeout = time.Nanosecond
	if _, err := tl.Metadata.Read(context.Background(), source); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("metadata deadline not enforced: %v", err)
	}
	tl.Metadata.Timeout = 20 * time.Second
	result, err := tl.Metadata.Read(context.Background(), source)
	if err != nil || result.Tool != metadata.GoExifModule || result.Orientation != 6 {
		t.Fatalf("metadata service did not recover: %+v, %v", result, err)
	}
}
