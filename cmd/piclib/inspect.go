package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"piclib/internal/bootstrap"
	"piclib/internal/imaging"
)

func inspect(ctx context.Context, options bootstrap.Options) error {
	directory, err := nativeDirectory(options.NativeDir)
	if err != nil {
		return err
	}
	tools, err := imaging.New(directory)
	if err != nil {
		return err
	}
	preview, err := tools.Render(ctx, options.Inspect, 1024, options.RawDecode)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", filepath.Base(options.Inspect), err)
	}
	if options.Preview != "" {
		if err := writePreview(options.Preview, preview.JPEG); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(preview)
}

func nativeDirectory(directory string) (string, error) {
	if directory == "" {
		executable, err := os.Executable()
		if err != nil {
			return "", err
		}
		directory = filepath.Dir(executable)
		if _, err := os.Stat(filepath.Join(directory, "piclib-raw-worker")); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			directory = filepath.Join(directory, "native", runtime.GOOS+"-"+runtime.GOARCH)
		}
	}
	return directory, nil
}

func writePreview(path string, data []byte) (result error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create new derivative (overwriting originals is forbidden): %w", err)
	}
	defer func() {
		result = errors.Join(result, file.Close())
		if result != nil {
			result = errors.Join(result, os.Remove(path))
		}
	}()
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}
