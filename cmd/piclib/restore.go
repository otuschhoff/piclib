package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/preservation"
)

func restore(options bootstrap.Options) (result error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	var water preservation.RestoreOptions
	if options.RestoreWatermark != "" {
		file, err := os.Open(options.RestoreWatermark)
		if err != nil {
			return err
		}
		var manifest preservation.Manifest
		decoder := json.NewDecoder(io.LimitReader(file, preservation.MaxManifestBytes+1))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&manifest); err != nil {
			return errors.Join(err, file.Close())
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return errors.Join(fmt.Errorf("one retained watermark manifest required"), file.Close())
		}
		if err := file.Close(); err != nil {
			return err
		}
		if manifest.Library == "" {
			return fmt.Errorf("retained watermark requires library identity")
		}
		water = preservation.RestoreOptions{Library: manifest.Library, HighWater: manifest.HighWater}
	}
	archivePath := options.RestoreBackup
	if options.RestorePortable != "" {
		archivePath = options.RestorePortable
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	var manifest preservation.Manifest
	if options.RestoreBackup != "" {
		manifest, err = preservation.RestoreBackup(ctx, file, options.Library, water)
	} else {
		manifest, err = preservation.RestorePortable(ctx, file, options.Library, options.RestoreOriginals, water)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(manifest)
}
