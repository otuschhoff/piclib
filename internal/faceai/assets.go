package faceai

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const Profile = "yunet2023-sface2021-ort124-transform1"
const modelCommit = "48b10fa505aeb51fbd127fc60a5c660040e823b7"

type Asset struct {
	Name, URL, SHA256, License string
	Bytes                      int64
}

var detector = Asset{"yunet.onnx", "https://media.githubusercontent.com/media/opencv/opencv_zoo/" + modelCommit + "/models/face_detection_yunet/face_detection_yunet_2023mar.onnx", "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4", "MIT", 232589}
var recognizer = Asset{"sface.onnx", "https://media.githubusercontent.com/media/opencv/opencv_zoo/" + modelCommit + "/models/face_recognition_sface/face_recognition_sface_2021dec.onnx", "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79", "Apache-2.0", 38696353}
var runtimeArchive = Asset{"runtime.tgz", "https://github.com/microsoft/onnxruntime/releases/download/v1.24.4/onnxruntime-osx-arm64-1.24.4.tgz", "93787795f47e1eee369182e43ed51b9e5da0878ab0346aecf4258979b8bba989", "MIT and bundled third-party notices", 30937282}
var runtimeFiles = map[string]string{
	"libonnxruntime.1.24.4.dylib": "872533f130f1839a5bc01788ddb4f75c83a189763441ba1178788ed965449289",
	"LICENSE.runtime":             "2f07c72751aed99790b8a4869cf2311df85a860b22ded05fa22803587a48922c",
	"NOTICE.runtime":              "0e07b95f3a8d6230037707c5c4a2b554d12c4cb67369669ac255635528ffcee2",
}

func Assets(recognition bool) []Asset {
	result := []Asset{runtimeArchive, detector,
		{"LICENSE.yunet", "https://raw.githubusercontent.com/opencv/opencv_zoo/" + modelCommit + "/models/face_detection_yunet/LICENSE", "c83b8120c50ccbd4c4f96edf53141bdd566ebb8f8e9227e415326aa1b1aba958", "MIT", 0},
	}
	if recognition {
		result = append(result, recognizer, Asset{"LICENSE.sface", "https://raw.githubusercontent.com/opencv/opencv_zoo/" + modelCommit + "/models/face_recognition_sface/LICENSE", "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30", "Apache-2.0", 0})
	}
	return result
}

func supported() error {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return fmt.Errorf("local AI is validated only on macOS ARM64")
	}
	return nil
}
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("AI state must be a private regular directory")
	}
	return nil
}
func verified(path, expected string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128<<20 {
		return fmt.Errorf("unsafe AI component")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("AI component checksum mismatch")
	}
	return nil
}

// Verify never discovers libraries from global loader paths.
func Verify(dir string, recognition bool) error {
	if err := supported(); err != nil {
		return err
	}
	for _, asset := range Assets(recognition) {
		if asset.Name == "runtime.tgz" {
			continue
		}
		if err := verified(filepath.Join(dir, asset.Name), asset.SHA256); err != nil {
			return fmt.Errorf("%s: %w", asset.Name, err)
		}
	}
	for name, hash := range runtimeFiles {
		if err := verified(filepath.Join(dir, name), hash); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func download(ctx context.Context, dir string, asset Asset) (result error) {
	path := filepath.Join(dir, asset.Name)
	if err := verified(path, asset.SHA256); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, file.Close())
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	request, err := http.NewRequestWithContext(ctx, "GET", asset.URL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 8 || req.URL.Scheme != "https" {
			return fmt.Errorf("unsafe AI download redirect")
		}
		host := req.URL.Hostname()
		if host != "github.com" && host != "raw.githubusercontent.com" && host != "media.githubusercontent.com" && host != "release-assets.githubusercontent.com" {
			return fmt.Errorf("unexpected AI download host")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("AI download HTTP status %d", response.StatusCode)
	}
	limit := asset.Bytes
	if limit == 0 {
		limit = 32768
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit || asset.Bytes > 0 && n != asset.Bytes || hex.EncodeToString(hash.Sum(nil)) != asset.SHA256 {
		return fmt.Errorf("AI download length/checksum mismatch")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return nil
}

// Install is invoked only by explicit model-download consent, never at startup.
func Install(ctx context.Context, dir string, recognition, consent bool) error {
	if !consent {
		return fmt.Errorf("explicit model/runtime download consent required")
	}
	if err := supported(); err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	for _, asset := range Assets(recognition) {
		if err := download(ctx, dir, asset); err != nil {
			return err
		}
	}
	file, err := os.Open(filepath.Join(dir, runtimeArchive.Name))
	if err != nil {
		return err
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer reader.Close()
	archive := tar.NewReader(reader)
	found := map[string]bool{}
	for {
		entry, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := ""
		switch entry.Name {
		case "onnxruntime-osx-arm64-1.24.4/lib/libonnxruntime.1.24.4.dylib":
			name = "libonnxruntime.1.24.4.dylib"
		case "onnxruntime-osx-arm64-1.24.4/LICENSE":
			name = "LICENSE.runtime"
		case "onnxruntime-osx-arm64-1.24.4/ThirdPartyNotices.txt":
			name = "NOTICE.runtime"
		default:
			continue
		}
		if entry.Typeflag != tar.TypeReg || entry.Size < 1 || entry.Size > 64<<20 || found[name] {
			return fmt.Errorf("unsafe runtime archive component")
		}
		found[name] = true
		path := filepath.Join(dir, name)
		if err := verified(path, runtimeFiles[name]); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := publishRuntime(dir, path, archive, entry.Size, runtimeFiles[name]); err != nil {
			return err
		}
	}
	if len(found) != len(runtimeFiles) {
		return fmt.Errorf("runtime archive missing required components")
	}
	return Verify(dir, recognition)
}

func Directory(library string) string { return filepath.Join(library, "optional-ai", Profile) }
func publishRuntime(dir, path string, input io.Reader, size int64, expected string) (result error) {
	out, err := os.CreateTemp(dir, ".runtime-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(out.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	hash := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(out, hash), input, size)
	if err := errors.Join(copyErr, out.Sync(), out.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("runtime payload checksum mismatch")
	}
	return os.Rename(out.Name(), path)
}
func cleanModelError(err error) error {
	if err == nil {
		return nil
	}
	// Native diagnostics can contain model paths. Keep IPC/log errors categorical.
	if strings.Contains(err.Error(), "context") {
		return fmt.Errorf("local inference interrupted")
	}
	return fmt.Errorf("local inference failed")
}
