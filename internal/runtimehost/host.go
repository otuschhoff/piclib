package runtimehost

import (
	"context"
	"crypto/rand"
	"crypto/tls"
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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/sessions"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/drivesync"
	"github.com/otuschhoff/piclib/internal/faceai"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/preservation"
	"github.com/otuschhoff/piclib/internal/prototype"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/statistics"
)

type Actions struct {
	OpenOAuthURL        func(string) error
	ConnectionRequested func(DesktopConnectionDTO)
	LibraryFailure      func(string)
	ChooseFiles         func()
	ChooseFolder        func() (string, error)
	GridResult          func(GridReport, error)
	Ready               func()
	RequestClose        func()
	Keep                func()
	Quit                func()
}

type ListenerError struct {
	Desktop bool
	Err     error
}

type Host struct {
	statistics          *statistics.Service
	driveCallbackServer *http.Server
	driveMu             sync.Mutex
	drive               *drivesync.Service
	clock               func() time.Time
	enrollmentMu        sync.Mutex
	visitors            map[string]*visitorRequest
	enrollments         map[string]*connectionRequest
	zipHashMu           sync.Mutex
	zipHashes           map[string]string
	zipHashLoaded       bool
	zipHashInFlight     map[string]bool
	takeoutFilesMu      sync.Mutex
	takeoutFilesCache   map[string]cachedTakeoutFiles
	takeoutCountsCache  map[string]int
	enrollmentRates     map[string]enrollmentRate
	admissionMu         sync.Mutex
	admissions          map[catalog.ID]admission
	preservationOnce    sync.Once
	preservation        *preservation.Service
	planSlots           chan struct{}
	uploadMu            sync.Mutex
	importMu            sync.Mutex
	namedPlacesMu       sync.Mutex
	similarityMu        sync.Mutex
	similarityJobMu     sync.Mutex
	similarityCancel    context.CancelFunc
	similarityDone      chan struct{}
	similarityState     SimilarityJobDTO
	originalSlots       chan struct{}
	importIntent        ImportIntent
	intentRevision      int64
	scanner             *scanning.Service
	ai                  *faceai.Service
	jobs                *jobs.Engine
	operations          *operations.Engine
	store               *catalog.Store
	catalogCancel       func()
	catalogDone         <-chan struct{}
	serverConfig        bootstrap.ServerConfig
	cursorKey           []byte
	authMu              sync.Mutex
	authWork            chan struct{}
	prototype           *prototype.Library
	opMu                sync.Mutex
	closeMu             sync.Mutex
	mu                  sync.Mutex
	assets              fs.FS
	root                string
	listen              string
	smoke               bool
	closed              bool
	desktop             *listener
	browser             *listener
	browserHTTP         *listener
	sharing             bool
	browserErr          string
	revision            int64
	catalogRevision     int64
	jobRevision         int64
	checks              int64
	closeAsked          bool
	actions             Actions
	subscribers         map[chan struct{}]struct{}
	Errors              chan ListenerError
}

func (h *Host) SetStatistics(service *statistics.Service) { h.statistics = service }

type ownerSession struct {
	principal catalog.Principal
	csrf      string
	expires   time.Time
	revoked   chan struct{}
	token     string
	deviceID  string
	tokenID   string
	bearer    bool
}

type listener struct {
	origins     map[string]string
	redirectURL string
	csrfKey     []byte
	cookies     *sessions.CookieStore
	remote      bool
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
	key := make([]byte, 32)
	rand.Read(key)
	return &Host{
		planSlots: make(chan struct{}, 2),
		cursorKey: key, authWork: make(chan struct{}, 2), originalSlots: make(chan struct{}, 4),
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
	l, err := h.start("127.0.0.1:0", true, bootstrap.ServerConfig{})
	if err != nil {
		return "", err
	}
	h.desktop = l
	return l.url + "/#desktop=" + l.code, nil
}

func (h *Host) StartBrowser(address string) error {
	return h.StartBrowserConfirmed(address, h.ServerConfig().AllowRemote)
}

func (h *Host) SetServerConfig(config bootstrap.ServerConfig) {
	h.mu.Lock()
	h.serverConfig = config
	h.mu.Unlock()
}

func (h *Host) StartBrowserConfirmed(address string, confirmed bool) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	config := h.ServerConfig()
	if err := config.Validate(address, confirmed); err != nil {
		return h.browserFailure(err)
	}
	h.mu.Lock()
	if h.closed || h.browser != nil {
		h.mu.Unlock()
		return fmt.Errorf("browser access is already running or host is closed")
	}
	h.mu.Unlock()
	remote, _ := bootstrap.ListenRemote(address)
	if remote || config.PublicURL != "" {
		if h.store == nil {
			return h.browserFailure(fmt.Errorf("owner setup is required before remote exposure"))
		}
		owner, err := h.store.Owner(context.Background())
		if err != nil {
			return h.browserFailure(err)
		}
		if owner.Hash == "" {
			return h.browserFailure(fmt.Errorf("set up the owner through private local access before remote exposure"))
		}
	}
	l, err := h.start(address, false, config)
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
	return h.stopBrowserMode(true)
}

func (h *Host) stopBrowserMode(revoke bool) error {
	h.mu.Lock()
	l := h.browser
	secondary := h.browserHTTP
	h.browser = nil
	h.browserHTTP = nil
	h.sharing = false
	h.closeAsked = false
	h.changedLocked()
	h.mu.Unlock()
	if l == nil {
		return nil
	}
	var err error
	for _, current := range []*listener{l, secondary} {
		if current == nil {
			continue
		}
		if revoke && h.store != nil {
			err = errors.Join(err, h.store.RevokeRemoteSessions(context.Background(), current.url))
		}
		err = errors.Join(err, current.stop())
	}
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
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	h.opMu.Lock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		h.opMu.Unlock()
		return nil
	}
	h.closed = true
	if h.catalogCancel != nil {
		h.catalogCancel()
		h.catalogCancel = nil
	}
	catalogDone := h.catalogDone
	h.similarityJobMu.Lock()
	if h.similarityCancel != nil {
		h.similarityCancel()
		h.similarityCancel = nil
	}
	simDone := h.similarityDone
	h.similarityJobMu.Unlock()
	desktop := h.desktop
	sharing := h.sharing
	h.mu.Unlock()
	if catalogDone != nil {
		<-catalogDone
	}
	if simDone != nil {
		<-simDone
	}
	err := h.stopBrowserMode(sharing)
	h.opMu.Unlock()
	if desktop != nil {
		err = errors.Join(err, desktop.stop())
	}
	err = errors.Join(err, h.stopDriveCallback())
	if h.scanner != nil {
		err = errors.Join(err, h.scanner.Close())
	}
	if h.statistics != nil {
		err = errors.Join(err, h.statistics.Close())
	}
	h.driveMu.Lock()
	drive := h.drive
	h.driveMu.Unlock()
	if drive != nil {
		err = errors.Join(err, drive.Close())
	}
	return err
}

func (h *Host) State(desktop bool) State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stateLocked(desktop)
}

func (h *Host) stateLocked(desktop bool) State {
	status := BrowserStatus{Listen: h.listen, Error: h.browserErr}
	if h.browser != nil {
		status.Running, status.URL = true, h.browser.url
		status.Connections = h.browser.connections.Load()
		if h.browserHTTP != nil {
			status.Connections += h.browserHTTP.connections.Load()
		}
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

func (h *Host) catalogChangedLocked() {
	h.catalogRevision++
	h.changedLocked()
}

func (h *Host) jobChangedLocked() {
	h.jobRevision++
	h.changedLocked()
}

func (h *Host) start(address string, desktop bool, config bootstrap.ServerConfig) (*listener, error) {
	tlsConfig, err := validateTLS(config, address)
	if err != nil {
		return nil, err
	}
	socket, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	l, err := h.prepareListener(socket, address, desktop, config, tlsConfig)
	if err != nil {
		return nil, errors.Join(err, socket.Close())
	}
	h.serveListener(l)
	return l, nil
}

func (h *Host) prepareListener(socket net.Listener, address string, desktop bool, config bootstrap.ServerConfig, tlsConfig *tls.Config) (*listener, error) {
	cookies := cookieStore()
	var csrfKey []byte
	if !desktop && h.store != nil {
		auth, encryption, err := h.store.RemoteKeys(context.Background())
		if err != nil {
			return nil, fmt.Errorf("load protected remote session keys: %w", err)
		}
		cookies = sessions.NewCookieStore(auth, encryption)
		cookies.MaxAge(90 * 24 * 60 * 60)
		csrfKey = auth
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &listener{
		cookies: cookies, csrfKey: csrfKey,
		host: h, desktop: desktop, url: "http://" + socket.Addr().String(),
		cookie: listenerCookieName(h.root, desktop), ctx: ctx, cancel: cancel, socket: socket,
		code: secret(), codeExpires: time.Now().Add(time.Minute),
		sessions: make(map[string]ownerSession),
	}
	if tlsConfig != nil {
		socket = tls.NewListener(socket, tlsConfig)
		l.socket = socket
		l.url = "https://" + socket.Addr().String()
	}
	if config.PublicURL != "" {
		l.url = config.PublicURL
	}
	remote, _ := bootstrap.ListenRemote(address)
	l.remote = !desktop && (remote || config.PublicURL != "")
	if l.remote {
		l.code = ""
	}
	if strings.HasPrefix(l.url, "https://") {
		l.cookie = "__Host-" + l.cookie
	}
	l.server = &http.Server{
		Handler: l, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: cookieRecoveryHeaderLimit,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	return l, nil
}

func (h *Host) serveListener(l *listener) {
	go func() {
		if err := l.server.Serve(l.socket); err != nil && !errors.Is(err, http.ErrServerClosed) {
			desktop := l.desktop
			slog.Error("runtime listener failed", "desktop", desktop, "error", err)
			l.cancel()
			if !desktop {
				h.opMu.Lock()
				h.mu.Lock()
				current := h.browser == l || h.browserHTTP == l
				h.mu.Unlock()
				if current {
					err = errors.Join(err, h.stopBrowser())
					h.browserFailure(err)
				}
				h.opMu.Unlock()
			}
			select {
			case h.Errors <- ListenerError{Desktop: desktop, Err: err}:
			default:
			}
		}
	}()
}

func (l *listener) stop() error {
	l.cancel()
	l.host.cancelConnections(l)
	l.mu.Lock()
	for token := range l.sessions {
		l.revokeLocked(token)
	}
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
	// Shutdown may run before Serve has registered this socket.
	if closeErr := l.socket.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		err = errors.Join(err, closeErr)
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
