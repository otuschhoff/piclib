package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Include current sources, including new Go files, without archiving a worktree
// wholesale or copying dependency caches, photographs, or local library state.
func sourceArchive(root, destination string) (result error) {
	file, err := os.CreateTemp(filepath.Dir(destination), ".piclib-source-*.tar.gz")
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, file.Close())
		if result != nil {
			if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
				result = errors.Join(result, err)
			}
		}
	}()
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)
	add := func(path string, entry fs.FileInfo) error {
		if !entry.Mode().IsRegular() {
			return fmt.Errorf("nonregular source component: %s", path)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(entry, "")
		if err != nil {
			return err
		}
		header.Name = "github.com/otuschhoff/piclib/" + filepath.ToSlash(relative)
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(archive, input, entry.Size())
		return errors.Join(copyErr, input.Close())
	}
	for _, name := range []string{"go.mod", "go.sum", "Makefile", "assets.go", "assets_test.go", "README.md", "DESIGN.md",
		"frontend/package.json", "frontend/package-lock.json", "frontend/.npmrc", "frontend/index.html",
		"frontend/vite.config.ts", "frontend/svelte.config.js", "frontend/tsconfig.json", "frontend/tsconfig.node.json"} {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if err := add(path, info); err != nil {
			return err
		}
	}
	for _, dir := range []string{"cmd", "internal", "native", "frontend/src", "frontend/dist"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("source archive refuses symlink: %s", path)
			}
			if entry.IsDir() {
				return nil
			}
			extension := filepath.Ext(path)
			if dir != "frontend/dist" {
				switch extension {
				case ".go", ".sql", ".json", ".ts", ".js", ".svelte", ".css", ".html", ".svg", ".md", ".txt":
				default:
					if len(entry.Name()) < 7 || entry.Name()[:7] != "LICENSE" {
						return nil
					}
				}
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return add(path, info)
		})
		if err != nil {
			return err
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return os.Rename(file.Name(), destination)
}
