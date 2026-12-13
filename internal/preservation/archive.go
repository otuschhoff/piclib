package preservation

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

const MaxArchiveBytes int64 = 64 << 30
const MaxMembers = 6000
const MaxManifestBytes = 16 << 20

type Member struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Format     string            `json:"format"`
	Library    string            `json:"library"`
	Schema     int               `json:"schema"`
	HighWater  catalog.HighWater `json:"highWater"`
	Biometrics bool              `json:"biometrics"`
	Members    []Member          `json:"members"`
	Warnings   []string          `json:"warnings"`
	Portable   json.RawMessage   `json:"portable,omitempty"`
	Sidecars   []PortableSidecar `json:"sidecars,omitempty"`
}
type PortableSidecar struct {
	File   catalog.ID `json:"file"`
	Member string     `json:"member"`
}

func memberName(name string) error {
	if name == "" || name == "." || len(name) > 256 || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") || name == ".." || strings.HasPrefix(name, "../") || name == "manifest.json" {
		return fmt.Errorf("unsafe preservation archive member")
	}
	return nil
}
func hashMember(ctx context.Context, root, name string) (out Member, result error) {
	if err := memberName(name); err != nil {
		return out, err
	}
	filePath := filepath.Join(root, filepath.FromSlash(name))
	info, err := os.Lstat(filePath)
	if err != nil {
		return out, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 0 || info.Size() > MaxArchiveBytes {
		return out, fmt.Errorf("unsafe preservation component")
	}
	file, err := os.Open(filePath)
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	hash := sha256.New()
	n, err := copyContext(ctx, hash, file, info.Size())
	if err != nil {
		return out, err
	}
	return Member{Name: name, Bytes: n, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}
func copyContext(ctx context.Context, dst io.Writer, src io.Reader, expected int64) (int64, error) {
	if expected < 0 || expected > MaxArchiveBytes {
		return 0, fmt.Errorf("preservation member byte budget exceeded")
	}
	buffer := make([]byte, 128<<10)
	var copied int64
	for copied < expected {
		if err := ctx.Err(); err != nil {
			return copied, err
		}
		want := int64(len(buffer))
		if expected-copied < want {
			want = expected - copied
		}
		n, err := io.ReadFull(src, buffer[:want])
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			copied += int64(written)
			if writeErr != nil {
				return copied, writeErr
			}
			if written != n {
				return copied, io.ErrShortWrite
			}
		}
		if err != nil {
			return copied, err
		}
	}
	return copied, nil
}
func writeArchive(ctx context.Context, root, destination string, manifest Manifest) (result error) {
	if len(manifest.Members) > MaxMembers {
		return fmt.Errorf("preservation member count exceeded")
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if len(data) > MaxManifestBytes {
		return fmt.Errorf("preservation manifest budget exceeded")
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("preservation destination already exists or is inaccessible")
	}
	file, err := os.CreateTemp(filepath.Dir(destination), ".archive-")
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			result = errors.Join(result, file.Close())
		}
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)
	if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := archive.Write(data); err != nil {
		return err
	}
	seen := map[string]bool{}
	var total int64
	for _, member := range manifest.Members {
		if err := memberName(member.Name); err != nil {
			return err
		}
		if seen[member.Name] || member.Bytes < 0 || member.Bytes > MaxArchiveBytes-total {
			return fmt.Errorf("duplicate or oversized preservation member")
		}
		total += member.Bytes
		seen[member.Name] = true
		actual, err := hashMember(ctx, root, member.Name)
		if err != nil {
			return err
		}
		if actual != member {
			return fmt.Errorf("preservation component changed before archiving")
		}
		if err := archive.WriteHeader(&tar.Header{Name: member.Name, Mode: 0600, Size: member.Bytes, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		input, err := os.Open(filepath.Join(root, filepath.FromSlash(member.Name)))
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, copyErr := copyContext(ctx, io.MultiWriter(archive, hash), input, member.Bytes)
		if err := errors.Join(copyErr, input.Close()); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != member.SHA256 {
			return fmt.Errorf("preservation component changed while archiving")
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() > MaxArchiveBytes {
		return fmt.Errorf("compressed preservation archive byte budget exceeded")
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		closed = true
		return err
	}
	closed = true
	return publishPath(file.Name(), destination)
}

func unpackArchive(ctx context.Context, input io.Reader, destination string) (out Manifest, result error) {
	limited := &io.LimitedReader{R: input, N: MaxArchiveBytes + 1}
	buffered := bufio.NewReader(limited)
	compressed, err := gzip.NewReader(buffered)
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, compressed.Close()) }()
	compressed.Multistream(false)
	archive := tar.NewReader(compressed)
	first, err := archive.Next()
	if err != nil {
		return out, err
	}
	if first.Name != "manifest.json" || first.Typeflag != tar.TypeReg || first.Size < 1 || first.Size > MaxManifestBytes {
		return out, fmt.Errorf("bounded first preservation manifest required")
	}
	decoder := json.NewDecoder(archive)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return out, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("one preservation manifest required")
	}
	if len(out.Members) > MaxMembers {
		return out, fmt.Errorf("preservation archive member count exceeded")
	}
	seen := map[string]bool{}
	var total int64
	for _, member := range out.Members {
		if err := memberName(member.Name); err != nil {
			return out, err
		}
		digest, err := hex.DecodeString(member.SHA256)
		if seen[member.Name] || member.Bytes < 0 || member.Bytes > MaxArchiveBytes-total || err != nil || len(digest) != 32 || hex.EncodeToString(digest) != member.SHA256 {
			return out, fmt.Errorf("invalid preservation inventory")
		}
		total += member.Bytes
		seen[member.Name] = true
		header, err := archive.Next()
		if err != nil {
			return out, err
		}
		if header.Typeflag != tar.TypeReg || header.Name != member.Name || header.Size != member.Bytes || header.Linkname != "" {
			return out, fmt.Errorf("preservation archive inventory mismatch")
		}
		target := filepath.Join(destination, filepath.FromSlash(member.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return out, err
		}
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return out, err
		}
		hash := sha256.New()
		_, copyErr := copyContext(ctx, io.MultiWriter(file, hash), archive, member.Bytes)
		if err := errors.Join(copyErr, file.Sync(), file.Close()); err != nil {
			return out, err
		}
		if hex.EncodeToString(hash.Sum(nil)) != member.SHA256 {
			return out, fmt.Errorf("preservation checksum mismatch")
		}
	}
	if _, err := archive.Next(); !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("unexpected preservation archive tail")
	}
	tail, err := io.ReadAll(io.LimitReader(compressed, 1025))
	if err != nil {
		return out, err
	}
	if len(tail) > 1024 {
		return out, fmt.Errorf("oversized preservation padding")
	}
	for _, b := range tail {
		if b != 0 {
			return out, fmt.Errorf("unexpected preservation payload tail")
		}
	}
	if _, err := buffered.ReadByte(); !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("unexpected compressed preservation tail")
	}
	if limited.N == 0 {
		return out, fmt.Errorf("compressed preservation archive byte budget exceeded")
	}
	return out, nil
}
