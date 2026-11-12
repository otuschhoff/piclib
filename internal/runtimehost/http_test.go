package runtimehost

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
)

type failingResponseWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (w failingResponseWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestReplyWriteErrors(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, test := range []struct {
		name  string
		err   error
		value any
		level string
	}{
		{"broken pipe", syscall.EPIPE, "page", "DEBUG"},
		{"wrapped reset", fmt.Errorf("socket write: %w", syscall.ECONNRESET), "page", "DEBUG"},
		{"closed pipe", io.ErrClosedPipe, "page", "ERROR"},
		{"other failure", errors.New("write failure"), "page", "ERROR"},
		{"JSON encoding failure", syscall.EPIPE, make(chan int), "ERROR"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
			reply(failingResponseWriter{httptest.NewRecorder(), test.err}, 200, test.value)
			if text := output.String(); !strings.Contains(text, "level="+test.level) || !strings.Contains(text, `msg="write API response"`) {
				t.Fatalf("unexpected response write log: %s", text)
			}
		})
	}
}
