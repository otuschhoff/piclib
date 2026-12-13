package runtimehost

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

type guardedOriginal struct {
	io.ReadSeeker
	ctx     context.Context
	check   func() error
	failure error
}

func (g *guardedOriginal) Read(p []byte) (int, error) {
	if err := g.ctx.Err(); err != nil {
		g.failure = err
		return 0, err
	}
	if err := g.check(); err != nil {
		g.failure = err
		return 0, err
	}
	if len(p) > 128<<10 {
		p = p[:128<<10]
	}
	n, err := g.ReadSeeker.Read(p)
	if err != nil && err != io.EOF {
		g.failure = err
	}
	return n, err
}
func (l *listener) mediaRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	s := l.host.scanner
	if s == nil {
		problem(w, 503, "Production media unavailable")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/media/files/"), "/")
	if len(parts) != 2 || (parts[1] != "original" && parts[1] != "preview") {
		problem(w, 404, "Media not found")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["revision"]) != 1 {
		problem(w, 400, "One source revision required")
		return
	}
	id, err := catalog.ParseID(parts[0])
	if err != nil {
		problem(w, 400, "Invalid file ID")
		return
	}
	revision := query.Get("revision")
	if parts[1] == "preview" {
		thumb, err := s.Preview(r.Context(), id, revision)
		if !l.active(session) {
			problem(w, 401, "Media session expired")
			return
		}
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Piclib-Preview", "oriented-1280; RAW uses embedded preview or decoded sensor fallback")
		if thumb.Offline {
			w.Header().Set("X-Piclib-Source-State", "offline")
		}
		if _, err := w.Write(thumb.JPEG); err != nil {
			slog.Warn("write viewer preview", "error", err)
		}
		return
	}
	select {
	case l.host.originalSlots <- struct{}{}:
		defer func() { <-l.host.originalSlots }()
	default:
		problem(w, 503, "Original transfer limit reached")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	file, err := s.Store.ObservedFile(r.Context(), id)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if scanning.SourceRevision(file) != revision {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	root, err := s.Store.AuthorizedRoot(r.Context(), file.RootID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	check := func() error {
		grant, err := s.Store.AuthorizedRoot(r.Context(), file.RootID)
		if err != nil {
			return err
		}
		p, err := s.Store.Photo(r.Context(), file.PhotoID)
		if err != nil {
			return err
		}
		current, err := s.Store.ObservedFile(r.Context(), id)
		if err != nil {
			return err
		}
		if !grant.Active || grant.Revision != root.Revision || p.Deleted || current.Status == "retired" || scanning.SourceRevision(current) != revision {
			return catalog.ErrConflict
		}
		if !l.active(session) {
			return fmt.Errorf("media session expired")
		}
		return nil
	}
	if err := check(); err != nil {
		l.jobProblem(w, err)
		return
	}
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(2 * time.Minute)); err != nil {
		slog.Warn("set original transfer deadline", "error", err)
	}
	started := false
	err = s.Verifier.WithFile(ctx, root.Source, file.RelativePath, file.Signature, func(fd *os.File) error {
		if err := check(); err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(file.RelativePath)}))
		w.Header().Set("ETag", `"`+revision+`"`)
		started = true
		reader := &guardedOriginal{ReadSeeker: fd, ctx: ctx, check: check}
		http.ServeContent(w, r.WithContext(ctx), path.Base(file.RelativePath), time.Time{}, reader)
		return reader.failure
	})
	if err != nil {
		if !started {
			l.jobProblem(w, err)
		} else {
			slog.Warn("original transfer incomplete or source changed", "file_id", id, "code", source.Classify(err).Code, "error", err)
		}
	}
}
