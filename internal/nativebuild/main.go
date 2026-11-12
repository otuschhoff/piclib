package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"piclib/internal/fixturedata"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	target := flag.String("target", runtime.GOOS+"/"+runtime.GOARCH, "native worker OS/architecture")
	fixtures := flag.Bool("fixtures", false, "restore licensed, checksum-pinned native test fixtures only")
	flag.Parse()
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	cache := filepath.Join(root, ".native-cache")
	if *fixtures {
		return restoreFixtures(root, cache)
	}
	if *target != "darwin/arm64" {
		return fmt.Errorf("native imaging build currently targets darwin/arm64 only (Intel and Linux deferred)")
	}
	data, err := os.ReadFile("native/dependencies.json")
	if err != nil {
		return err
	}
	var deps map[string]dependency
	if err := json.Unmarshal(data, &deps); err != nil {
		return err
	}
	source, err := os.ReadFile("native/raw_worker.cpp")
	if err != nil {
		return err
	}
	keyInput := append(data, source...)
	for _, path := range []string{"internal/nativebuild/main.go", "internal/nativebuild/download.go", "native/NOTICE.txt", "native/LICENSE.go-exif", "native/LICENSE.x-text", "native/LICENSE.auth"} {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		keyInput = append(keyInput, content...)
	}
	key := fmt.Sprintf("%x", sha256.Sum256(keyInput))
	bundle := filepath.Join(root, "bin", "native", strings.ReplaceAll(*target, "/", "-"))
	if err := os.RemoveAll(filepath.Join(bundle, "exiftool")); err != nil {
		return fmt.Errorf("remove obsolete generated ExifTool bundle: %w", err)
	}
	if stamp, err := os.ReadFile(filepath.Join(bundle, "build-stamp")); err == nil && string(stamp) == key {
		complete := true
		for _, path := range []string{"piclib-raw-worker", "LICENSE.go-exif", "LICENSE.x-text", "LICENSE.auth", "raw_worker.cpp", "raw_worker.o", "libraw_r.a",
			"LibRaw-source.tar.gz", "LICENSE.LibRaw.LGPL", "LICENSE.LibRaw.CDDL",
			"COPYRIGHT.LibRaw", "NOTICE.txt", "components.json"} {
			if info, err := os.Stat(filepath.Join(bundle, path)); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				complete = false
				break
			}
		}
		if complete {
			return nil
		}
	}
	for _, name := range []string{"libraw"} {
		dep := deps[name]
		archive := filepath.Join(cache, name+"-"+dep.Version+".tar.gz")
		if err := download(dep.URL, dep.SHA256, archive); err != nil {
			return err
		}
	}
	work := filepath.Join(cache, "build-"+strings.ReplaceAll(*target, "/", "-")+"-"+key[:12])
	libraw := filepath.Join(work, "libraw")
	if err := extract(filepath.Join(cache, "libraw-"+deps["libraw"].Version+".tar.gz"), libraw); err != nil {
		return err
	}
	const arch = "arm64"
	const flags = "-O2 -arch arm64 -mmacosx-version-min=15.0"
	env := append(os.Environ(), "CC=clang", "CXX=clang++", "CFLAGS="+flags, "CXXFLAGS="+flags, "LDFLAGS="+flags)
	if err := command(libraw, env, "./configure", "--disable-shared", "--enable-static", "--disable-openmp", "--disable-lcms", "--disable-jpeg", "--disable-zlib", "--disable-examples", "--host=arm-apple-darwin"); err != nil {
		return err
	}
	if err := command(libraw, env, "make", "-j2", "lib/libraw_r.la"); err != nil {
		return err
	}
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		return err
	}
	if err := command(root, nil, "clang++", "-std=c++11", "-O2", "-arch", arch, "-mmacosx-version-min=15.0", "-I"+libraw, "-c", "native/raw_worker.cpp", "-o", filepath.Join(bundle, "raw_worker.o")); err != nil {
		return err
	}
	library := filepath.Join(libraw, "lib/.libs/libraw_r.a")
	if err := command(root, nil, "clang++", "-arch", arch, "-mmacosx-version-min=15.0", filepath.Join(bundle, "raw_worker.o"), library, "-o", filepath.Join(bundle, "piclib-raw-worker")); err != nil {
		return err
	}
	copies := map[string]string{
		"native/raw_worker.cpp": "raw_worker.cpp", "native/NOTICE.txt": "NOTICE.txt",
		"native/LICENSE.go-exif":              "LICENSE.go-exif",
		"native/LICENSE.x-text":               "LICENSE.x-text",
		"native/LICENSE.auth":                 "LICENSE.auth",
		"native/dependencies.json":            "components.json",
		filepath.Join(libraw, "LICENSE.LGPL"): "LICENSE.LibRaw.LGPL",
		filepath.Join(libraw, "LICENSE.CDDL"): "LICENSE.LibRaw.CDDL",
		filepath.Join(libraw, "COPYRIGHT"):    "COPYRIGHT.LibRaw",
		library:                               "libraw_r.a",
		filepath.Join(cache, "libraw-"+deps["libraw"].Version+".tar.gz"): "LibRaw-source.tar.gz",
	}
	for from, to := range copies {
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(bundle, to), data, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(bundle, "build-stamp"), []byte(key), 0o644)
}

func command(directory string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = directory, env, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", name, err)
	}
	return nil
}

func restoreFixtures(root, cache string) error {
	fixtures, err := fixturedata.Manifest()
	if err != nil {
		return err
	}
	for name, fixture := range fixtures {
		if filepath.Base(name) != name || fixture.License != "CC0-1.0" {
			return fmt.Errorf("fixture must have a safe name and explicit CC0 license: %s", name)
		}
		if err := download(fixture.URL, fixture.SHA256, filepath.Join(cache, "fixtures", name)); err != nil {
			return err
		}
	}
	return nil
}
