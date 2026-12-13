package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

// grantCache is a protected credential-store record, never a report or DTO.
type grantCache struct {
	Version  int             `json:"version"`
	Expires  int64           `json:"expires"`
	FolderID string          `json:"generated_folder"`
	Secret   json.RawMessage `json:"secret"`
}

func (grantCache) String() string     { return "protected live grant [redacted]" }
func (g grantCache) GoString() string { return g.String() }

func cacheError() error {
	return fmt.Errorf("protected live cache unavailable, expired, or insecure; no credential details printed")
}

func secureCacheDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", cacheError()
	}
	dir := filepath.Dir(abs)
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil || canonical != dir {
		return "", cacheError()
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !ownedByCurrentUser(info) {
		return "", cacheError()
	}
	return abs, nil
}

func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func loadGrantCache(path string, oauth *driveprovider.OAuth) (*driveprovider.Session, string, error) {
	path, err := secureCacheDirectory(path)
	if err != nil {
		return nil, "", err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !ownedByCurrentUser(info) || info.Size() > 128<<10 {
		return nil, "", cacheError()
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", cacheError()
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, "", cacheError()
	}
	b, err := io.ReadAll(io.LimitReader(f, 128<<10+1))
	if err != nil || len(b) > 128<<10 {
		return nil, "", cacheError()
	}
	var record grantCache
	if json.Unmarshal(b, &record) != nil || record.Version != 1 || record.FolderID == "" ||
		record.Expires <= time.Now().Unix() || record.Expires > time.Now().Add(2*time.Hour).Unix() {
		return nil, "", cacheError()
	}
	session, err := oauth.Restore(record.Secret)
	if err != nil {
		return nil, "", cacheError()
	}
	return session, record.FolderID, nil
}

func saveGrantCache(path string, session *driveprovider.Session, folderID string) error {
	path, err := secureCacheDirectory(path)
	if err != nil {
		return err
	}
	if existing, err := os.Lstat(path); err == nil {
		if !existing.Mode().IsRegular() || existing.Mode().Perm() != 0600 || !ownedByCurrentUser(existing) {
			return cacheError()
		}
	} else if !os.IsNotExist(err) {
		return cacheError()
	}
	secret, err := session.MarshalSecret()
	if err != nil {
		return cacheError()
	}
	b, err := json.Marshal(grantCache{Version: 1, Expires: time.Now().Add(2 * time.Hour).Unix(), FolderID: folderID, Secret: secret})
	if err != nil {
		return cacheError()
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return cacheError()
	}
	pending := path + ".pending-" + hex.EncodeToString(random)
	f, err := os.OpenFile(pending, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return cacheError()
	}
	defer os.Remove(pending)
	if _, err = f.Write(b); err != nil {
		f.Close()
		return cacheError()
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return cacheError()
	}
	if err = f.Close(); err != nil {
		return cacheError()
	}
	if err = os.Rename(pending, path); err != nil {
		return cacheError()
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return cacheError()
	}
	defer dir.Close()
	if dir.Sync() != nil {
		return cacheError()
	}
	return nil
}
