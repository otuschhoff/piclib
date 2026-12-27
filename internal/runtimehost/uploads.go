package runtimehost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

type UploadCommand struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Bytes  string `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type UploadDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Bytes   string `json:"bytes"`
	Offset  string `json:"offset"`
	SHA256  string `json:"sha256"`
	State   string `json:"state"`
	Expires string `json:"expires"`
}

func uploadDTO(u catalog.Upload) UploadDTO {
	return UploadDTO{u.ID, u.Name, strconv.FormatInt(u.Bytes, 10), strconv.FormatInt(u.Offset, 10), u.SHA256, u.State, time.Unix(u.Expires, 0).UTC().Format(time.RFC3339)}
}
func uploadName(u catalog.Upload) string { return u.ID + strings.ToLower(path.Ext(u.Name)) }
func validPhotoExtension(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".orf":
		return true
	}
	return false
}
func (h *Host) uploadRoot() (source.Root, error) {
	return source.UploadRoot(h.root, true)
}
func (l *listener) uploadFailure(w http.ResponseWriter, err error) {
	slog.Warn("upload rejected", "request_id", w.Header().Get("X-Piclib-Request-ID"), "error", err)
	if errors.Is(err, context.DeadlineExceeded) {
		problemCode(w, 503, "busy", "Takeout file inspection timed out; retry or use a smaller batch")
		return
	}
	if errors.Is(err, context.Canceled) {
		problemCode(w, 503, "canceled", "Request canceled; retry when ready")
		return
	}
	problem(w, 409, err.Error())
}
func (l *listener) uploadsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.operations == nil || l.host.scanner == nil {
		problem(w, 503, "Staging unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Upload queries unsupported")
		return
	}
	h := l.host
	h.uploadMu.Lock()
	defer h.uploadMu.Unlock()
	root, err := h.uploadRoot()
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if r.URL.Path == "/api/v1/uploads" {
		if r.Method != "POST" {
			problem(w, 405, "POST required")
			return
		}
		var input UploadCommand
		if !decode(w, r, &input) {
			return
		}
		id, err := uuid.Parse(input.ID)
		n, parseErr := strconv.ParseInt(input.Bytes, 10, 64)
		if err != nil || id.String() != input.ID || parseErr != nil || strconv.FormatInt(n, 10) != input.Bytes || n < 1 || n > source.MaxBytes || len(input.Name) > 255 || source.Relative(input.Name) != nil || strings.Contains(input.Name, "/") || !validPhotoExtension(input.Name) {
			problem(w, 400, "Invalid upload UUID, photo filename or size (maximum 8 GiB)")
			return
		}
		if old, err := h.store.Upload(r.Context(), input.ID); err == nil {
			if old.Name != input.Name || old.Bytes != n || old.SHA256 != input.SHA256 {
				problem(w, 409, "Upload UUID reused with different content")
				return
			}
			if old.Signature == nil && old.State != "expired" {
				old, err = h.initializeUpload(r.Context(), root, old)
				if err != nil {
					l.uploadFailure(w, fmt.Errorf("upload creation needs review; an unjournaled staging inode is never adopted: %w", err))
					return
				}
			}
			reply(w, 200, uploadDTO(old))
			return
		} else if !errorsNotFound(err) {
			l.jobProblem(w, err)
			return
		}
		u := catalog.Upload{ID: input.ID, Name: input.Name, Bytes: n, SHA256: input.SHA256, Expires: time.Now().Add(24 * time.Hour).Unix()}
		if err := h.store.CreateUpload(r.Context(), u); err != nil {
			l.organizationProblem(w, err)
			return
		}
		u, err = h.initializeUpload(r.Context(), root, u)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		reply(w, 200, uploadDTO(u))
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/uploads/"), "/")
	if len(parts) < 1 || len(parts) > 2 {
		problem(w, 404, "Upload route not found")
		return
	}
	u, err := h.store.Upload(r.Context(), parts[0])
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if len(parts) == 1 && r.Method == "GET" {
		reply(w, 200, uploadDTO(u))
		return
	}
	if len(parts) != 2 || r.Method != "POST" {
		problem(w, 405, "POST action required")
		return
	}
	if parts[1] == "expire" {
		var confirmation OperationCommand
		if !decode(w, r, &confirmation) {
			return
		}
		if !confirmation.Confirmed {
			problem(w, 400, "Explicit staging cleanup confirmation required")
			return
		}
		if err := h.store.UploadReleasable(r.Context(), u.ID); err != nil {
			l.jobProblem(w, err)
			return
		}
		if u.State != "expired" && u.Signature == nil {
			if _, err := root.Inspect(uploadName(u)); err == nil {
				problem(w, 409, "Unjournaled private staging inode retained; inspect/remove that exact upload path manually before retrying cleanup")
				return
			} else if !errors.Is(err, os.ErrNotExist) {
				l.uploadFailure(w, err)
				return
			}
		}
		if u.State != "expired" && u.Signature != nil {
			if err := root.RemoveStaged(uploadName(u), *u.Signature); err != nil {
				l.uploadFailure(w, err)
				return
			}
		}
		if err := h.store.ExpireUpload(r.Context(), u.ID); err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, OK{true})
		return
	}
	if u.State == "expired" || u.Expires <= time.Now().Unix() {
		problem(w, 409, "Upload expired; explicitly discard its staging to release quota")
		return
	}
	if parts[1] == "complete" {
		if u.State == "complete" {
			reply(w, 200, uploadDTO(u))
			return
		}
		if u.Offset != u.Bytes || u.Signature == nil {
			problem(w, 409, "Upload incomplete")
			return
		}
		verified, err := (&source.Verifier{}).Verify(r.Context(), root, uploadName(u), *u.Signature, nil)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		if u.SHA256 != verified.SHA256 {
			problem(w, 409, "Full upload checksum mismatch; staging retained")
			return
		}
		if _, err := l.inspectImport(r.Context(), root, uploadName(u), *u.Signature); err != nil {
			l.uploadFailure(w, err)
			return
		}
		if err := h.store.CompleteUpload(r.Context(), u, verified.SHA256); err != nil {
			l.jobProblem(w, err)
			return
		}
		u.SHA256 = verified.SHA256
		u.State = "complete"
		reply(w, 200, uploadDTO(u))
		return
	}
	if parts[1] != "chunk" || u.State != "receiving" || u.Signature == nil {
		problem(w, 409, "Upload is not receiving chunks")
		return
	}
	offset, err := strconv.ParseInt(r.Header.Get("X-Piclib-Offset"), 10, 64)
	kind, _, typeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || offset != u.Offset || kind != "application/octet-stream" || typeErr != nil || r.ContentLength < 1 || r.ContentLength > 8<<20 || u.Offset+r.ContentLength > u.Bytes {
		problem(w, 409, "Expected exact committed offset and 1-8 MiB octet-stream chunk within file size")
		return
	}
	sig, err := root.StageChunk(r.Context(), uploadName(u), u.Signature, u.Offset, r.ContentLength, r.Header.Get("X-Piclib-SHA256"), http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if err := h.store.AdvanceUpload(r.Context(), u, u.Offset+r.ContentLength, sig); err != nil {
		l.jobProblem(w, err)
		return
	}
	u.Offset += r.ContentLength
	u.Signature = &sig
	reply(w, 200, uploadDTO(u))
}

func (h *Host) initializeUpload(ctx context.Context, root source.Root, u catalog.Upload) (catalog.Upload, error) {
	empty := sha256.Sum256(nil)
	sig, err := root.StageChunk(ctx, uploadName(u), nil, 0, 0, hex.EncodeToString(empty[:]), bytes.NewReader(nil))
	if err != nil {
		return u, err
	}
	if err := h.store.AdvanceUpload(ctx, u, 0, sig); err != nil {
		return u, err
	}
	u.Signature = &sig
	u.State = "receiving"
	return u, nil
}

func (l *listener) inspectImport(ctx context.Context, root source.Root, name string, sig source.Signature) (out catalog.Extraction, err error) {
	if !validPhotoExtension(name) {
		return out, fmt.Errorf("unsupported import extension")
	}
	err = (&source.Verifier{}).WithFile(ctx, root, name, sig, func(file *os.File) error { var err error; out, err = l.host.scanner.Extract(ctx, file); return err })
	if err != nil {
		return out, err
	}
	if out.Width < 1 || out.Height < 1 || out.Width > 32768 || out.Height > 32768 || int64(out.Width)*int64(out.Height) > 64_000_000 {
		return out, fmt.Errorf("decoded dimensions exceed import limits")
	}
	switch out.Format {
	case "jpeg", "png", "tiff", "orf":
	default:
		return out, fmt.Errorf("unsupported actual image format %q", out.Format)
	}
	return out, nil
}
