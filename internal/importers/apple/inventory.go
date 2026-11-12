package apple

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
)

const (
	maxEntries            = 100_000
	maxDepth              = 32
	maxSourceBytes  int64 = 256 << 30
	maxCatalogBytes int64 = 512 << 20
	maxCatalogs           = 32
)

type entry struct {
	name   string
	info   os.FileInfo
	hash   string
	prefix []byte
}

func unchanged(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func openSource(root *os.Root, name string, expected os.FileInfo) (*os.File, error) {
	if err := sourceAvailable(expected); err != nil {
		return nil, fmt.Errorf("source %q: %w", name, err)
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open source %q read-only: %w", name, err)
	}
	info, err := file.Stat()
	if err != nil || !unchanged(expected, info) || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errors.Join(fmt.Errorf("source changed or is not a regular file/directory: %q", name), err, file.Close())
	}
	if err := sourceAvailable(info); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func stream(ctx context.Context, file *os.File, writer io.Writer, limit int64) (int64, error) {
	buffer := make([]byte, 64<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := file.Read(buffer)
		total += int64(n)
		if total > limit {
			return total, fmt.Errorf("source exceeds bounded byte budget")
		}
		if n > 0 {
			written, err := writer.Write(buffer[:n])
			if err != nil {
				return total, err
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

type headerHash struct {
	hash   io.Writer
	prefix []byte
}

func (h *headerHash) Write(data []byte) (int, error) {
	if len(h.prefix) < 32 {
		h.prefix = append(h.prefix, data[:min(32-len(h.prefix), len(data))]...)
	}
	return h.hash.Write(data)
}

func inventory(ctx context.Context, root *os.Root) ([]entry, int64, error) {
	var entries []entry
	var total int64
	var visit func(string, int) error
	visit = func(name string, depth int) (result error) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > maxDepth || len(entries) >= maxEntries {
			return fmt.Errorf("package exceeds depth/entry budget (%d levels, %d entries)", maxDepth, maxEntries)
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("unsafe source entry %q: symbolic links and special files are not followed; inspect a regular closed copy", name)
		}
		file, err := openSource(root, name, info)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, file.Close()) }()
		index := len(entries)
		entries = append(entries, entry{name: name, info: info})
		if info.IsDir() {
			for {
				children, err := file.ReadDir(128)
				if err != nil && err != io.EOF {
					return err
				}
				for _, child := range children {
					if err := visit(path.Join(name, child.Name()), depth+1); err != nil {
						return err
					}
				}
				if err == io.EOF {
					break
				}
			}
		} else {
			if info.Size() > maxSourceBytes-total {
				return fmt.Errorf("package exceeds %d-byte source budget", maxSourceBytes)
			}
			hash := sha256.New()
			output := &headerHash{hash: hash}
			n, err := stream(ctx, file, output, maxSourceBytes-total)
			if err != nil {
				return fmt.Errorf("hash source %q: %w", name, err)
			}
			if n != info.Size() {
				return fmt.Errorf("source size changed or does not describe regular file contents: %q", name)
			}
			total += n
			entries[index].hash = hex.EncodeToString(hash.Sum(nil))
			entries[index].prefix = output.prefix
		}
		after, err := root.Lstat(name)
		if err != nil || !unchanged(info, after) {
			return errors.Join(fmt.Errorf("source changed during inventory: %q; quit the Apple app and retry with a closed copy", name), err)
		}
		return nil
	}
	if err := visit(".", 0); err != nil {
		return nil, 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	return entries, total, nil
}

func digest(entries []entry) string {
	hash := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(hash, "%d:%s:%d:%d:%s\n", len(e.name), e.name, e.info.Mode(), e.info.Size(), e.hash)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func compare(before, after []entry) error {
	if len(before) != len(after) {
		return fmt.Errorf("source package entry set changed; inspect a closed copy")
	}
	for i, a := range before {
		b := after[i]
		if a.name != b.name || a.hash != b.hash || !unchanged(a.info, b.info) {
			return fmt.Errorf("source package changed at %q; quit the Apple app and retry with a closed copy", a.name)
		}
	}
	return nil
}

func group(name string) string {
	first, _, _ := strings.Cut(name, "/")
	switch strings.ToLower(first) {
	case "masters", "originals", "versions", "previews", "resources", "database":
		return strings.ToLower(first)
	default:
		return "other"
	}
}
