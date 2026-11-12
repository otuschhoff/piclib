package bootstrap

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

type ServerConfig struct {
	PublicURL   string `json:"publicURL"`
	TLSCert     string `json:"tlsCert"`
	TLSKey      string `json:"tlsKey"`
	AllowRemote bool   `json:"-"`
}

func ListenRemote(address string) (bool, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false, fmt.Errorf("listen requires a literal IP:port")
	}
	ip := net.ParseIP(host)
	n, parseErr := strconv.Atoi(port)
	if ip == nil || parseErr != nil || n < 0 || n > 65535 {
		return false, fmt.Errorf("listen requires a literal IP and port 0-65535")
	}
	return !ip.IsLoopback(), nil
}

func (c ServerConfig) Validate(address string, confirmed bool) error {
	remote, err := ListenRemote(address)
	if err != nil {
		return err
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return fmt.Errorf("TLS certificate and key must be configured together")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(c.PublicURL, "?#") || u.Path != "" || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
			return fmt.Errorf("public URL must be a canonical HTTPS origin without path, credentials, query or fragment")
		}
		if u.Hostname() == "" || u.Hostname() == "0.0.0.0" || u.Hostname() == "::" {
			return fmt.Errorf("public URL requires a concrete hostname")
		}
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
			if ip.String() != u.Hostname() || ip.IsUnspecified() || ip.Zone() != "" {
				return fmt.Errorf("public IP origin must be canonical")
			}
		} else {
			host, err := idna.Lookup.ToASCII(u.Hostname())
			if err != nil || host != u.Hostname() || host != strings.ToLower(host) || strings.HasSuffix(host, ".") {
				return fmt.Errorf("public DNS origin must use canonical lowercase ASCII/punycode")
			}
			last := host[strings.LastIndex(host, ".")+1:]
			if strings.Trim(last, "0123456789") == "" || (strings.HasPrefix(last, "0x") && strings.Trim(last[2:], "0123456789abcdef") == "") {
				return fmt.Errorf("public origin must not use a noncanonical numeric IP alias")
			}
		}
		if u.Port() != "" {
			n, err := strconv.Atoi(u.Port())
			if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != u.Port() || n == 443 {
				return fmt.Errorf("invalid public URL port")
			}
		}
	}
	if remote && (!confirmed || c.PublicURL == "" || c.TLSCert == "") {
		return fmt.Errorf("non-loopback binding requires explicit confirmation, owner setup, direct TLS and a public HTTPS origin")
	}
	if !remote && c.PublicURL != "" && c.TLSCert == "" {
		return nil
	}
	if c.PublicURL != "" && c.TLSCert != "" {
		_, port, _ := net.SplitHostPort(address)
		u, _ := url.Parse(c.PublicURL)
		publicPort := u.Port()
		if publicPort == "" {
			publicPort = "443"
		}
		if port != publicPort {
			return fmt.Errorf("direct TLS listen port must match public URL port")
		}
	}
	return nil
}
