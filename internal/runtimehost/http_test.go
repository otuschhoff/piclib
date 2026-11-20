package runtimehost

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
)

type failingResponseWriter struct {
	http.ResponseWriter
	err error
}

func (w failingResponseWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestReplyWriteErrors(t *testing.T) {
	restore := slog.Default()
	t.Cleanup(func() { slog.SetDefault(restore) })
	for _, tt := range []struct {
		name  string
		err   error
		value any
		level string
	}{
		{"broken pipe", syscall.EPIPE, "page", "DEBUG"},
		{"wrapped reset", fmt.Errorf("socket write: %w", syscall.ECONNRESET), "page", "DEBUG"},
		{"other write error", io.ErrClosedPipe, "page", "ERROR"},
		{"JSON encoding error", syscall.EPIPE, make(chan int), "ERROR"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
			reply(failingResponseWriter{httptest.NewRecorder(), tt.err}, http.StatusOK, tt.value)
			if text := output.String(); !strings.Contains(text, "level="+tt.level) || !strings.Contains(text, `msg="write API response"`) {
				t.Fatalf("unexpected response write log: %s", text)
			}
		})
	}
}
