package runtimehost

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"time"

	"github.com/otuschhoff/piclib/internal/bootstrap"
)

func (h *Host) ServerConfig() bootstrap.ServerConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.serverConfig
}

func (h *Host) ConfigureServer(address string, config bootstrap.ServerConfig, confirmed bool) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	unavailable := h.closed || h.browser != nil
	h.mu.Unlock()
	if unavailable {
		return fmt.Errorf("stop browser access before changing HTTPS settings")
	}
	if err := config.Validate(address, confirmed); err != nil {
		return err
	}
	if _, err := validateTLS(config, address); err != nil {
		return err
	}
	config.AllowRemote = false
	h.mu.Lock()
	h.serverConfig = config
	h.listen = address
	h.changedLocked()
	h.mu.Unlock()
	return nil
}

func validateTLS(config bootstrap.ServerConfig, address string) (*tls.Config, error) {
	if config.TLSCert == "" {
		return nil, nil
	}
	certPEM, err := readTLSFile(config.TLSCert, false)
	if err != nil {
		return nil, err
	}
	keyPEM, err := readTLSFile(config.TLSKey, true)
	if err != nil {
		return nil, err
	}
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate/key: %w", err)
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return nil, err
	}
	if time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return nil, fmt.Errorf("TLS certificate is not currently valid")
	}
	hostname, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if config.PublicURL != "" {
		public, err := url.Parse(config.PublicURL)
		if err != nil {
			return nil, err
		}
		hostname = public.Hostname()
	}
	if err := leaf.VerifyHostname(hostname); err != nil {
		return nil, fmt.Errorf("TLS certificate/origin mismatch: %w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}, nil
}

func readTLSFile(path string, private bool) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("TLS file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("TLS files must be regular files")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open TLS file: %w", err)
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("TLS files must be regular files of at most 1 MiB")
	}
	if private && info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("TLS private key must be owner-only (mode 0600 or stricter)")
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("TLS file exceeds 1 MiB")
	}
	return data, nil
}
