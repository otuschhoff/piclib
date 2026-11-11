package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"piclib/internal/worker"
)

const ExifToolVersion = "13.63"

type Result struct {
	Source      string                     `json:"source"`
	ToolVersion string                     `json:"toolVersion"`
	Orientation int                        `json:"orientation"`
	Assumed     bool                       `json:"orientationAssumed"`
	Tags        map[string]json.RawMessage `json:"tags"`
	Warnings    []string                   `json:"warnings"`
}

type Reader struct {
	Script     string
	Supervisor *worker.Supervisor
}

func (r Reader) Read(ctx context.Context, path string) (Result, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return Result{}, err
	}
	file, err := os.Open(absolute)
	if err != nil {
		return Result{}, fmt.Errorf("metadata source: %w", err)
	}
	defer file.Close()
	return r.ReadFile(ctx, file)
}

// ReadFile uses the same open source as the decoder, even if its pathname is renamed.
func (r Reader) ReadFile(ctx context.Context, file *os.File) (Result, error) {
	info, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 512<<20 {
		return Result{}, fmt.Errorf("metadata source must be a non-empty regular file <=512 MiB")
	}
	if r.Supervisor == nil || !filepath.IsAbs(r.Script) {
		return Result{}, fmt.Errorf("ExifTool requires an absolute bundled script and supervisor")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	args := []string{r.Script, "-config", "", "-j", "-G1:4", "-a", "-n", "-struct", "-charset", "filename=UTF8", "--", "/dev/fd/3"}
	data, err := r.Supervisor.Run(ctx, "/usr/bin/perl", args, file, 2<<20)
	if err != nil {
		return Result{}, fmt.Errorf("read metadata for %s: %w", filepath.Base(file.Name()), err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var rows []map[string]json.RawMessage
	if err := decoder.Decode(&rows); err != nil {
		return Result{}, fmt.Errorf("invalid ExifTool JSON: %w", err)
	}
	if len(rows) != 1 || decoder.Decode(new(any)) != io.EOF {
		return Result{}, fmt.Errorf("ExifTool must return exactly one metadata object")
	}
	result := Result{Source: file.Name(), Tags: rows[0], Orientation: 1, Assumed: true, Warnings: []string{}}
	// These describe descriptor transport, not the photograph's original name/location.
	for _, key := range []string{"SourceFile", "System:FileName", "System:Directory"} {
		delete(result.Tags, key)
	}
	for key, value := range result.Tags {
		switch {
		case key == "ExifTool:ExifToolVersion":
			result.ToolVersion = strings.Trim(string(value), `"`)
		case key == "IFD0:Orientation":
			if err := json.Unmarshal(value, &result.Orientation); err != nil || string(value) == "null" || result.Orientation < 1 || result.Orientation > 8 {
				return Result{}, fmt.Errorf("invalid EXIF orientation: %s", value)
			}
			result.Assumed = false
		case strings.HasSuffix(key, ":Error"):
			return Result{}, fmt.Errorf("ExifTool per-file error: %s", value)
		case strings.HasSuffix(key, ":Warning"):
			result.Warnings = append(result.Warnings, string(value))
		}
	}
	if result.ToolVersion != ExifToolVersion {
		return Result{}, fmt.Errorf("ExifTool version %q != pinned %s", result.ToolVersion, ExifToolVersion)
	}
	return result, nil
}
