package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/otuschhoff/piclib/internal/fixturedata"
	"github.com/otuschhoff/piclib/internal/imaging"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	target := flag.String("target", runtime.GOOS+"/"+runtime.GOARCH, "package OS/architecture")
	fixtures := flag.Bool("fixtures", false, "restore licensed, checksum-pinned test fixtures only")
	sources := flag.Bool("source", false, "include current application source and prebuilt frontend for relinking")
	flag.Parse()
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if *fixtures {
		return restoreFixtures(root, filepath.Join(root, ".native-cache"))
	}
	if *target != "darwin/arm64" {
		return fmt.Errorf("packaging currently targets darwin/arm64 only (Intel and Linux deferred)")
	}
	data, err := os.ReadFile(filepath.Join(root, "native/dependencies.json"))
	if err != nil {
		return err
	}
	var components map[string]struct{ Module, Version, Sum, GoModSum, License string }
	if err := json.Unmarshal(data, &components); err != nil {
		return err
	}
	dep, ok := components["libraw-go"]
	if !ok || len(components) != 1 || dep.Module != imaging.RawModule || dep.Version != imaging.RawVersion || dep.License != "LGPL-2.1-only" {
		return fmt.Errorf("RAW package manifest differs from the pinned adapter")
	}
	cmd := exec.Command("go", "list", "-m", "-json", imaging.RawModule)
	cmd.Dir = root
	listed, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("resolve RAW module: %w", err)
	}
	var selected struct {
		Version string
		Replace *json.RawMessage
	}
	if err := json.Unmarshal(listed, &selected); err != nil {
		return err
	}
	if selected.Version != dep.Version || selected.Replace != nil {
		return fmt.Errorf("RAW packaging requires the pinned, unreplaced module")
	}
	cmd = exec.Command("go", "mod", "download", "-json", dep.Module+"@"+dep.Version)
	cmd.Dir = root
	downloaded, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("restore RAW module: %w", err)
	}
	var module struct{ Dir, Zip, Sum, GoModSum string }
	if err := json.Unmarshal(downloaded, &module); err != nil {
		return err
	}
	if module.Sum != dep.Sum || module.GoModSum != dep.GoModSum || module.Dir == "" || module.Zip == "" {
		return fmt.Errorf("RAW module checksum mismatch")
	}
	verify := exec.Command("go", "mod", "verify")
	verify.Dir = root
	if output, err := verify.CombinedOutput(); err != nil {
		return fmt.Errorf("verify module sources: %w: %s", err, output)
	}
	bundle := filepath.Join(root, "bin", "native", strings.ReplaceAll(*target, "/", "-"))
	if err := os.MkdirAll(bundle, 0o750); err != nil {
		return err
	}
	for _, name := range []string{"piclib-raw-worker", "raw_worker.cpp", "raw_worker.o", "libraw_r.a", "LibRaw-source.tar.gz", "LICENSE.LibRaw.LGPL", "LICENSE.LibRaw.CDDL", "COPYRIGHT.LibRaw", "build-stamp"} {
		if err := os.Remove(filepath.Join(bundle, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(bundle, "exiftool")); err != nil {
		return err
	}
	for from, to := range map[string]string{
		filepath.Join(root, "native/NOTICE.txt"):            "NOTICE.txt",
		filepath.Join(root, "native/LICENSE.go-exif"):       "LICENSE.go-exif",
		filepath.Join(root, "native/LICENSE.cwalk"):         "LICENSE.cwalk",
		filepath.Join(root, "native/LICENSE.x-text"):        "LICENSE.x-text",
		filepath.Join(root, "native/LICENSE.auth"):          "LICENSE.auth",
		filepath.Join(root, "native/LICENSE.goldmark"):      "LICENSE.goldmark",
		filepath.Join(root, "native/LICENSE.noble-hashes"):  "LICENSE.noble-hashes",
		filepath.Join(root, "native/LICENSE.onnxer"):        "LICENSE.onnxer",
		filepath.Join(root, "native/face-calibration.json"): "face-calibration.json",
		filepath.Join(root, "native/dependencies.json"):     "components.json",
		filepath.Join(module.Dir, "LICENSE"):                "LICENSE.libraw-go",
		filepath.Join(module.Dir, "COPYING.GPL"):            "COPYING.libraw-go.GPL",
		filepath.Join(module.Dir, "THIRD_PARTY.md"):         "THIRD_PARTY.libraw-go.md",
		module.Zip: "libraw-go-source.zip",
	} {
		content, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if len(content) == 0 {
			return fmt.Errorf("empty package component %s", from)
		}
		if err := os.WriteFile(filepath.Join(bundle, to), content, 0o644); err != nil {
			return err
		}
	}
	if *sources {
		return sourceArchive(root, filepath.Join(bundle, "Piclib-source.tar.gz"))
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
		urls := append([]string{fixture.URL}, fixture.FallbackURLs...)
		if err := downloadAny(urls, fixture.SHA256, filepath.Join(cache, "fixtures", name)); err != nil {
			return err
		}
	}
	return nil
}
