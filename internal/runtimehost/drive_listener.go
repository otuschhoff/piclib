package runtimehost

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// StartDriveCallback serves the registered loopback URI without sharing desktop
// credentials. It reuses a compatible browser listener; HTTPS requires the
// configured public listener. Call before starting listeners; Close stops it.
func (h *Host) StartDriveCallback(callback string, browserActive bool) error {
	if callback == "" {
		return nil
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed || h.driveCallbackServer != nil {
		return fmt.Errorf("Drive callback listener is already started or stopped")
	}
	uri, err := url.Parse(callback)
	if err != nil || uri.User != nil || uri.RawQuery != "" || uri.Fragment != "" || uri.Path != "/auth/callback" || uri.Opaque != "" {
		return fmt.Errorf("invalid registered Drive callback")
	}
	if uri.Scheme == "https" {
		if !browserActive || h.serverConfig.PublicURL+"/auth/callback" != callback {
			return fmt.Errorf("HTTPS Drive callback requires the matching configured browser public URL")
		}
		return nil
	}
	if uri.Scheme != "http" {
		return fmt.Errorf("Drive callback requires HTTPS or an explicit loopback HTTP address")
	}
	hostname := uri.Hostname()
	if hostname != "localhost" && hostname != "127.0.0.1" && hostname != "::1" {
		return fmt.Errorf("HTTP Drive callback must use a loopback host")
	}
	port, err := strconv.Atoi(uri.Port())
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("Drive callback requires an explicit registered port")
	}
	listenHost, listenPort, err := net.SplitHostPort(h.listen)
	compatibleHost := listenHost == hostname || (hostname == "localhost" && (listenHost == "127.0.0.1" || listenHost == "::1"))
	if err == nil && browserActive && compatibleHost && listenPort == uri.Port() && h.serverConfig.TLSCert == "" {
		return nil
	}
	if hostname == "localhost" {
		hostname = "127.0.0.1"
	}
	socket, err := net.Listen("tcp", net.JoinHostPort(hostname, uri.Port()))
	if err != nil {
		return fmt.Errorf("bind registered loopback Drive callback; choose a different runtime --listen port if occupied: %w", err)
	}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			if r.URL.Path != "/auth/callback" {
				http.NotFound(w, r)
				return
			}
			h.DriveCallback(w, r)
		}),
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second,
		IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	h.driveCallbackServer = server
	go func() {
		if err := server.Serve(socket); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Drive callback listener failed", "error", err)
			select {
			case h.Errors <- ListenerError{Err: err}:
			default:
			}
		}
	}()
	return nil
}

func (h *Host) EnsureDriveCallback(callback string) error {
	h.closeMu.Lock()
	if h.driveCallbackServer != nil {
		_ = h.stopDriveCallback()
	}
	h.closeMu.Unlock()
	h.mu.Lock()
	browserActive := h.browser != nil || h.browserHTTP != nil
	h.mu.Unlock()
	return h.StartDriveCallback(callback, browserActive)
}

func (h *Host) StopDriveCallback() error {
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	return h.stopDriveCallback()
}

func (h *Host) stopDriveCallback() error {
	if h.driveCallbackServer == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := h.driveCallbackServer.Shutdown(ctx)
	if err != nil {
		err = errors.Join(err, h.driveCallbackServer.Close())
	}
	h.driveCallbackServer = nil
	return err
}
