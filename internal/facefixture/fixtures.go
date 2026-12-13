package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/otuschhoff/piclib/internal/faceai"
)

type fixtureArchive struct {
	Name, URL, Hash, Prefix string
	Bytes                   int64
}

var fixtureArchives = []fixtureArchive{
	{"neutral_front.zip", "https://ndownloader.figshare.com/files/8541961", "9fe8aa6f722008edfdec2dd956572316a107590573b1239c080ae0a89d2fa001", "neutral_front/", 33860607},
	{"smiling_front.zip", "https://ndownloader.figshare.com/files/8541964", "69d3d80023345e358b9a5eac47ad9481dbb98985c84b5c56214b149f05690fca", "smiling_front/", 53522950},
}

func fixtureDigest(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 64<<20 {
		return "", fmt.Errorf("unsafe research fixture cache entry")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), errors.Join(err, f.Close())
}
func acquireFixture(ctx context.Context, dir string, a fixtureArchive, consent bool) (result error) {
	path := filepath.Join(dir, a.Name)
	if hash, err := fixtureDigest(path); err == nil {
		if hash != a.Hash {
			return fmt.Errorf("research fixture checksum mismatch")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !consent {
		return fmt.Errorf("explicit consented-research-fixture download required")
	}
	f, err := os.CreateTemp(dir, ".fixture-")
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, f.Close())
		if err := os.Remove(f.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 8 {
			return fmt.Errorf("unsafe fixture redirect")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("research fixture HTTP %d", resp.StatusCode)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, a.Bytes+1))
	if err != nil {
		return err
	}
	if n != a.Bytes || hex.EncodeToString(h.Sum(nil)) != a.Hash {
		return fmt.Errorf("research fixture length/hash mismatch")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func loadFixtures(ctx context.Context, dir string, consent bool) ([]faceai.CalibrationSample, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("research fixture cache must be private")
	}
	byIdentity := map[string]*faceai.CalibrationSample{}
	pattern := regexp.MustCompile(`^([0-9]{3})_[0-9]{2}\.jpg$`)
	for index, a := range fixtureArchives {
		if err := acquireFixture(ctx, dir, a, consent); err != nil {
			return nil, err
		}
		reader, err := zip.OpenReader(filepath.Join(dir, a.Name))
		if err != nil {
			return nil, err
		}
		for _, entry := range reader.File {
			if filepath.ToSlash(filepath.Dir(entry.Name)) != a.Prefix[:len(a.Prefix)-1] {
				continue
			}
			match := pattern.FindStringSubmatch(filepath.Base(entry.Name))
			if match == nil {
				continue
			}
			if entry.UncompressedSize64 > 2<<20 {
				reader.Close()
				return nil, fmt.Errorf("research image budget exceeded")
			}
			file, err := entry.Open()
			if err != nil {
				reader.Close()
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(file, 2<<20+1))
			closeErr := file.Close()
			if err := errors.Join(err, closeErr); err != nil {
				reader.Close()
				return nil, err
			}
			if len(data) > 2<<20 {
				reader.Close()
				return nil, fmt.Errorf("research image budget exceeded")
			}
			s := byIdentity[match[1]]
			if s == nil {
				s = &faceai.CalibrationSample{Identity: match[1]}
				byIdentity[match[1]] = s
			}
			if index == 0 {
				if s.Neutral != nil {
					reader.Close()
					return nil, fmt.Errorf("duplicate neutral identity")
				}
				s.Neutral = data
			} else {
				if s.Smiling != nil {
					reader.Close()
					return nil, fmt.Errorf("duplicate smiling identity")
				}
				s.Smiling = data
			}
		}
		if err := reader.Close(); err != nil {
			return nil, err
		}
	}
	ids := make([]string, 0, len(byIdentity))
	for id := range byIdentity {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var result []faceai.CalibrationSample
	for _, id := range ids {
		s := byIdentity[id]
		if s.Neutral == nil || s.Smiling == nil {
			return nil, fmt.Errorf("incomplete consented identity pair")
		}
		result = append(result, *s)
	}
	return result, nil
}
