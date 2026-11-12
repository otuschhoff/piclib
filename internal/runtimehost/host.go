package runtimehost

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"piclib/internal/bootstrap"
	"piclib/internal/prototype"
)

type Actions struct {
	ChooseFiles  func()
	GridResult   func(GridReport, error)
	Ready        func()
	RequestClose func()
	Keep         func()
	Quit         func()
}

type ListenerError struct {
	Desktop bool
	Err     error
}

type Host struct {
	prototype   *prototype.Library
	opMu        sync.Mutex
	mu          sync.Mutex
	assets      fs.FS
	root        string
	listen      string
	smoke       bool
	closed      bool
	desktop     *listener
	browser     *listener
	browserErr  string
	revision    int64
	checks      int64
	closeAsked  bool
	actions     Actions
	subscribers map[chan struct{}]struct{}
	Errors      chan ListenerError
}

type ownerSession struct {
	csrf    string
	expires time.Time
}

type listener struct {
	host        *Host
	desktop     bool
	url         string
	cookie      string
	server      *http.Server
	socket      net.Listener
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	code        string
	codeExpires time.Time
	sessions    map[string]ownerSession
	failures    int
	failSince   time.Time
	connections atomic.Int64
}

func New(assets fs.FS, root, listen string, smoke bool) *Host {
	return &Host{
		assets: assets, root: root, listen: listen, smoke: smoke,
		subscribers: make(map[chan struct{}]struct{}), Errors: make(chan ListenerError, 2),
	}
}

func secret() string {
	var data [32]byte
	// crypto/rand.Read is guaranteed to fill the buffer or terminate the process.
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func (h *Host) SetActions(actions Actions) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.actions = actions
}

func (h *Host) StartDesktop() (string, error) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.desktop != nil {
		return "", fmt.Errorf("desktop transport is already started or closed")
	}
	l, err := h.start("127.0.0.1:0", true)
	if err != nil {
		return "", err
	}
	h.desktop = l
	return l.url + "/#desktop=" + l.code, nil
}

func (h *Host) StartBrowser(address string) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if err := bootstrap.ValidateListen(address); err != nil {
		return h.browserFailure(err)
	}
	h.mu.Lock()
	if h.closed || h.browser != nil {
		h.mu.Unlock()
		return fmt.Errorf("browser access is already running or host is closed")
	}
	h.mu.Unlock()
	l, err := h.start(address, false)
	if err != nil {
		return h.browserFailure(fmt.Errorf("start browser access at %s: %w", address, err))
	}
	if err := l.writeAccess(); err != nil {
		return h.browserFailure(errors.Join(err, l.stop()))
	}
	h.mu.Lock()
	h.listen, h.browser, h.browserErr = address, l, ""
	h.changedLocked()
	h.mu.Unlock()
	slog.Info("browser access started", "url", l.url, "access_file", h.AccessFile())
	return nil
}

func (h *Host) browserFailure(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.browserErr = err.Error()
	h.changedLocked()
	return err
}

func (h *Host) AccessFile() string { return filepath.Join(h.root, "browser-access.json") }

func (h *Host) StopBrowser() error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	return h.stopBrowser()
}

func (h *Host) stopBrowser() error {
	h.mu.Lock()
	l := h.browser
	h.browser = nil
	h.closeAsked = false
	h.changedLocked()
	h.mu.Unlock()
	if l == nil {
		return nil
	}
	err := l.stop()
	if removeErr := os.Remove(h.AccessFile()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		err = errors.Join(err, fmt.Errorf("remove browser access file: %w", removeErr))
	}
	if err != nil {
		return h.browserFailure(err)
	}
	slog.Info("browser access stopped")
	return nil
}

func (h *Host) Close() error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	desktop := h.desktop
	h.mu.Unlock()
	err := h.stopBrowser()
	if desktop != nil {
		err = errors.Join(err, desktop.stop())
	}
	return err
}

func (h *Host) State(desktop bool) State {
	h.mu.Lock()
	defer h.mu.Unlock()
	status := BrowserStatus{Listen: h.listen, Error: h.browserErr}
	if h.browser != nil {
		status.Running, status.URL = true, h.browser.url
		status.Connections = h.browser.connections.Load()
		if desktop {
			status.AccessFile = h.AccessFile()
		}
	}
	return State{Revision: h.revision, Checks: h.checks, Browser: status, CloseRequested: desktop && h.closeAsked}
}

func (h *Host) RequestClose() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.browser == nil {
		return false
	}
	h.closeAsked = true
	h.changedLocked()
	return true
}

func (h *Host) changedLocked() {
	h.revision++
	for notify := range h.subscribers {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
}

func (h *Host) start(address string, desktop bool) (*listener, error) {
	socket, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &listener{
		host: h, desktop: desktop, url: "http://" + socket.Addr().String(),
		cookie: "piclib_" + secret(), ctx: ctx, cancel: cancel, socket: socket,
		code: secret(), codeExpires: time.Now().Add(time.Minute),
		sessions: make(map[string]ownerSession),
	}
	l.server = &http.Server{
		Handler: l, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := l.server.Serve(socket); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("runtime listener failed", "desktop", desktop, "error", err)
			l.cancel()
			if !desktop {
				h.opMu.Lock()
				h.mu.Lock()
				current := h.browser == l
				h.mu.Unlock()
				if current {
					err = errors.Join(err, h.stopBrowser())
					h.browserFailure(err)
				}
				h.opMu.Unlock()
			}
			h.Errors <- ListenerError{Desktop: desktop, Err: err}
		}
	}()
	return l, nil
}

func (l *listener) stop() error {
	l.cancel()
	l.mu.Lock()
	clear(l.sessions)
	l.code = ""
	l.mu.Unlock()
	l.server.SetKeepAlivesEnabled(false)
	// Allow incomplete requests to hit their read deadline before forcing shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := l.server.Shutdown(ctx)
	if err != nil {
		err = errors.Join(err, l.server.Close())
	}
	return err
}

func (l *listener) writeAccess() error {
	data, err := json.Marshal(Access{URL: l.url, Code: l.code})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(l.host.root, ".browser-access-*")
	if err != nil {
		return fmt.Errorf("create private browser access file: %w", err)
	}
	defer func() {
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("clean up access-file temporary", "error", err)
		}
	}()
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("write browser access file: %w", err)
	}
	if err := os.Rename(file.Name(), l.host.AccessFile()); err != nil {
		return fmt.Errorf("publish browser access file: %w", err)
	}
	return nil
}
