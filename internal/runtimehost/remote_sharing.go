package runtimehost

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"piclib/internal/bootstrap"
)

type RemoteSharingConfig struct {
	InterfaceID string `json:"interfaceId"`
	Port        int    `json:"port"`
	AllowHTTP   bool   `json:"allowHTTP"`
	EnableHTTPS bool   `json:"enableHTTPS"`
	ForceHTTPS  bool   `json:"forceHTTPS"`
}

type RemoteInterfaceDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type RemoteSharingDTO struct {
	Config                 RemoteSharingConfig  `json:"config"`
	Interfaces             []RemoteInterfaceDTO `json:"interfaces"`
	Hostname               string               `json:"hostname"`
	HTTPURL                string               `json:"httpURL"`
	HTTPSURL               string               `json:"httpsURL"`
	CertificateFingerprint string               `json:"certificateFingerprint"`
	CertificateExpires     string               `json:"certificateExpires"`
	Running                bool                 `json:"running"`
	LegacyMode             bool                 `json:"legacyMode"`
}

type RemoteSharingCommand struct {
	Action              string              `json:"action" ts:"'save' | 'start'"`
	Config              RemoteSharingConfig `json:"config"`
	ConfirmRemote       bool                `json:"confirmRemote"`
	ConfirmInsecureHTTP bool                `json:"confirmInsecureHTTP"`
}

func (input *RemoteSharingCommand) UnmarshalJSON(data []byte) error {
	var wire struct {
		Action *string `json:"action"`
		Config *struct {
			InterfaceID *string `json:"interfaceId"`
			Port        *int    `json:"port"`
			AllowHTTP   *bool   `json:"allowHTTP"`
			EnableHTTPS *bool   `json:"enableHTTPS"`
			ForceHTTPS  *bool   `json:"forceHTTPS"`
		} `json:"config"`
		ConfirmRemote       *bool `json:"confirmRemote"`
		ConfirmInsecureHTTP *bool `json:"confirmInsecureHTTP"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if wire.Action == nil || wire.Config == nil || wire.ConfirmRemote == nil || wire.ConfirmInsecureHTTP == nil {
		return fmt.Errorf("all sharing command fields are required")
	}
	config := wire.Config
	if config.InterfaceID == nil || config.Port == nil || config.AllowHTTP == nil || config.EnableHTTPS == nil || config.ForceHTTPS == nil {
		return fmt.Errorf("all sharing configuration fields are required")
	}
	*input = RemoteSharingCommand{*wire.Action,
		RemoteSharingConfig{*config.InterfaceID, *config.Port, *config.AllowHTTP, *config.EnableHTTPS, *config.ForceHTTPS},
		*wire.ConfirmRemote, *wire.ConfirmInsecureHTTP}
	return nil
}

type sharingInterface struct {
	RemoteInterfaceDTO
	address string
}

func sharingInterfaces() ([]sharingInterface, error) {
	out := []sharingInterface{
		{RemoteInterfaceDTO{"localhost", "Localhost (this computer only)"}, "127.0.0.1"},
		{RemoteInterfaceDTO{"all", "All interfaces (all assigned addresses)"}, "::"},
	}
	adapters, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	for _, adapter := range adapters {
		if adapter.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := adapter.Addrs()
		if err != nil {
			return nil, fmt.Errorf("list addresses for %s: %w", adapter.Name, err)
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err != nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
				continue
			}
			sum := sha256.Sum256([]byte(adapter.Name + "\x00" + ip.String()))
			out = append(out, sharingInterface{RemoteInterfaceDTO{
				"adapter-" + hex.EncodeToString(sum[:12]), adapter.Name + " — " + ip.String(),
			}, ip.String()})
		}
	}
	sort.Slice(out[2:], func(i, j int) bool { return out[i+2].Label < out[j+2].Label })
	return out, nil
}

func sharingHostname() (string, error) {
	name, err := os.Hostname()
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		data, commandErr := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "LocalHostName").Output()
		if commandErr != nil {
			return "", fmt.Errorf("read macOS local hostname: %w", commandErr)
		}
		name, err = strings.TrimSpace(string(data)), nil
	}
	if err != nil {
		return "", fmt.Errorf("read local hostname: %w", err)
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if !strings.HasSuffix(name, ".local") {
		// This identifies the machine; it does not register or advertise mDNS.
		name = strings.Split(name, ".")[0] + ".local"
	}
	label := strings.TrimSuffix(name, ".local")
	if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return "", fmt.Errorf("machine local hostname is invalid")
	}
	for _, c := range label {
		if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return "", fmt.Errorf("machine local hostname is invalid")
		}
	}
	return name, nil
}

func defaultRemoteSharing() RemoteSharingConfig {
	return RemoteSharingConfig{"localhost", 4444, true, true, true}
}

func (h *Host) sharingConfig() (RemoteSharingConfig, error) {
	config := defaultRemoteSharing()
	data, err := os.ReadFile(filepath.Join(h.root, "remote-sharing.json"))
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, fmt.Errorf("read remote sharing settings: %w", err)
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return config, fmt.Errorf("decode remote sharing settings: %w", err)
	}
	return config, nil
}

func validateSharing(config RemoteSharingConfig, interfaces []sharingInterface) (sharingInterface, error) {
	if !config.AllowHTTP && !config.EnableHTTPS {
		return sharingInterface{}, fmt.Errorf("enable at least one protocol")
	}
	if config.ForceHTTPS && !config.EnableHTTPS {
		return sharingInterface{}, fmt.Errorf("Force HTTPS requires HTTPS")
	}
	if config.Port < 1 || config.Port > 65535 || config.EnableHTTPS && config.Port > 65534 {
		return sharingInterface{}, fmt.Errorf("HTTP port must be 1–65534 when HTTPS is enabled, otherwise 1–65535")
	}
	for _, iface := range interfaces {
		if iface.ID == config.InterfaceID {
			return iface, nil
		}
	}
	return sharingInterface{}, fmt.Errorf("selected network interface/address is no longer assigned; choose an available interface")
}

func sharingQuery(query string) string {
	if query != "" {
		return "?" + query
	}
	return ""
}

func sharingURL(scheme, host string, port int) string {
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (h *Host) sharingSettings() (RemoteSharingDTO, error) {
	config, err := h.sharingConfig()
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	interfaces, err := sharingInterfaces()
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	hostname, err := sharingHostname()
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	out := RemoteSharingDTO{Config: config, Hostname: hostname, Interfaces: []RemoteInterfaceDTO{}}
	for _, iface := range interfaces {
		out.Interfaces = append(out.Interfaces, iface.RemoteInterfaceDTO)
	}
	host := hostname
	if config.InterfaceID == "localhost" {
		host = "localhost"
	} else {
		for _, iface := range interfaces {
			if iface.ID == config.InterfaceID && net.ParseIP(iface.address).IsLoopback() {
				host = "localhost"
			}
		}
	}
	if config.AllowHTTP {
		out.HTTPURL = sharingURL("http", host, config.Port)
	}
	if config.EnableHTTPS {
		out.HTTPSURL = sharingURL("https", host, config.Port+1)
	}
	identity, err := readSharingIdentity(filepath.Join(h.root, "remote-sharing-identity.pem"))
	if err == nil {
		sum := sha256.Sum256(identity.Certificate[0])
		out.CertificateFingerprint = strings.ToUpper(hex.EncodeToString(sum[:]))
		out.CertificateExpires = identity.Leaf.NotAfter.UTC().Format(time.RFC3339)
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	h.mu.Lock()
	out.Running = h.browser != nil
	out.LegacyMode = out.Running && !h.sharing
	if out.LegacyMode {
		out.HTTPURL, out.HTTPSURL = "", ""
		if strings.HasPrefix(h.browser.url, "https://") {
			out.HTTPSURL = h.browser.url
		} else {
			out.HTTPURL = h.browser.url
		}
	}
	h.mu.Unlock()
	return out, nil
}

func writeSharingFile(root, name string, data []byte) error {
	file, err := os.CreateTemp(root, ".remote-sharing-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(root, name)); err != nil {
		return err
	}
	dir, err := os.Open(root)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func readSharingIdentity(path string) (tls.Certificate, error) {
	data, err := readTLSFile(path, true)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return pair, fmt.Errorf("read remote sharing identity: %w", err)
	}
	pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
	return pair, err
}

func (h *Host) sharingIdentity(hostname string, ips []net.IP) (tls.Certificate, error) {
	path := filepath.Join(h.root, "remote-sharing-identity.pem")
	pair, err := readSharingIdentity(path)
	if err == nil {
		valid := pair.Leaf.VerifyHostname(hostname) == nil &&
			pair.Leaf.VerifyHostname("localhost") == nil &&
			!h.now().Before(pair.Leaf.NotBefore) && h.now().Add(24*time.Hour).Before(pair.Leaf.NotAfter)
		for _, ip := range ips {
			valid = valid && pair.Leaf.VerifyHostname(ip.String()) == nil
		}
		if valid {
			return pair, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return pair, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return pair, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return pair, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: hostname},
		NotBefore: h.now().Add(-5 * time.Minute), NotAfter: h.now().AddDate(1, 0, 0),
		DNSNames: []string{hostname, "localhost"}, IPAddresses: ips,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return pair, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return pair, err
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...)
	if err := writeSharingFile(h.root, "remote-sharing-identity.pem", data); err != nil {
		return pair, fmt.Errorf("persist remote sharing identity: %w", err)
	}
	return readSharingIdentity(path)
}

func (h *Host) configureRemoteSharing(input RemoteSharingCommand) (RemoteSharingDTO, error) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if input.Action != "save" && input.Action != "start" {
		return RemoteSharingDTO{}, fmt.Errorf("action must be save or start")
	}
	h.mu.Lock()
	unavailable := h.closed || h.browser != nil
	h.mu.Unlock()
	if unavailable {
		return RemoteSharingDTO{}, fmt.Errorf("stop current browser access before applying sharing settings")
	}
	interfaces, err := sharingInterfaces()
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	iface, err := validateSharing(input.Config, interfaces)
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	remote := !net.ParseIP(iface.address).IsLoopback()
	if input.Action == "start" && remote {
		if !input.ConfirmRemote {
			return RemoteSharingDTO{}, fmt.Errorf("confirm remote exposure before starting")
		}
		if input.Config.AllowHTTP && !input.Config.ForceHTTPS && !input.ConfirmInsecureHTTP {
			return RemoteSharingDTO{}, fmt.Errorf("explicitly confirm insecure remote HTTP before starting")
		}
		if h.store == nil {
			return RemoteSharingDTO{}, fmt.Errorf("owner setup is required before remote exposure")
		}
		owner, err := h.store.Owner(context.Background())
		if err != nil {
			return RemoteSharingDTO{}, err
		}
		if owner.Hash == "" {
			return RemoteSharingDTO{}, fmt.Errorf("set up the owner password through private local access before remote exposure")
		}
	}
	hostname, err := sharingHostname()
	if err != nil {
		return RemoteSharingDTO{}, err
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	aliases := []string{"localhost", "127.0.0.1", "::1"}
	host := "localhost"
	if remote {
		host = hostname
		aliases = []string{hostname}
	}
	for _, candidate := range interfaces {
		if candidate.ID == "all" || candidate.ID == "localhost" {
			continue
		}
		if iface.ID == "all" || candidate.address == iface.address {
			ips = append(ips, net.ParseIP(candidate.address))
			aliases = append(aliases, candidate.address)
		}
	}
	var tlsConfig *tls.Config
	if input.Config.EnableHTTPS {
		pair, err := h.sharingIdentity(hostname, ips)
		if err != nil {
			return RemoteSharingDTO{}, err
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	}
	var listeners []*listener
	cleanup := func() error {
		var result error
		for _, l := range listeners {
			l.cancel()
			result = errors.Join(result, l.socket.Close())
		}
		return result
	}
	if input.Action == "start" {
		for _, protocol := range []struct {
			enabled bool
			scheme  string
			port    int
			tls     *tls.Config
		}{
			{input.Config.EnableHTTPS, "https", input.Config.Port + 1, tlsConfig},
			{input.Config.AllowHTTP, "http", input.Config.Port, nil},
		} {
			if !protocol.enabled {
				continue
			}
			address := net.JoinHostPort(iface.address, strconv.Itoa(protocol.port))
			socket, err := net.Listen("tcp", address)
			if err != nil {
				return RemoteSharingDTO{}, errors.Join(fmt.Errorf("bind %s sharing: %w", protocol.scheme, err), cleanup())
			}
			origin := sharingURL(protocol.scheme, host, protocol.port)
			l, err := h.prepareListener(socket, address, false, bootstrap.ServerConfig{PublicURL: origin}, protocol.tls)
			if err != nil {
				return RemoteSharingDTO{}, errors.Join(err, socket.Close(), cleanup())
			}
			l.remote = remote
			if !remote {
				l.code = secret()
			}
			l.origins = make(map[string]string)
			for _, alias := range aliases {
				aliasOrigin := sharingURL(protocol.scheme, alias, protocol.port)
				l.origins[strings.TrimPrefix(aliasOrigin, protocol.scheme+"://")] = aliasOrigin
			}
			if protocol.scheme == "http" && input.Config.ForceHTTPS {
				l.redirectURL = sharingURL("https", host, input.Config.Port+1)
			}
			listeners = append(listeners, l)
		}
	}
	data, err := json.Marshal(input.Config)
	if err != nil {
		return RemoteSharingDTO{}, errors.Join(err, cleanup())
	}
	if len(listeners) > 0 {
		if err := listeners[0].writeAccess(); err != nil {
			return RemoteSharingDTO{}, errors.Join(err, cleanup())
		}
	}
	if err := writeSharingFile(h.root, "remote-sharing.json", data); err != nil {
		if len(listeners) > 0 {
			err = errors.Join(err, os.Remove(h.AccessFile()))
		}
		return RemoteSharingDTO{}, errors.Join(err, cleanup())
	}
	out, err := h.sharingSettings()
	if err != nil {
		if len(listeners) > 0 {
			err = errors.Join(err, os.Remove(h.AccessFile()))
		}
		return RemoteSharingDTO{}, errors.Join(err, cleanup())
	}
	h.mu.Lock()
	if len(listeners) > 0 {
		h.browser = listeners[0]
		if len(listeners) > 1 {
			h.browserHTTP = listeners[1]
		}
		h.sharing, h.browserErr = true, ""
		h.listen = net.JoinHostPort(iface.address, strconv.Itoa(input.Config.Port))
	}
	h.changedLocked()
	h.mu.Unlock()
	for _, l := range listeners {
		h.serveListener(l)
	}
	out.Running, out.LegacyMode = len(listeners) > 0, false
	return out, nil
}

func (l *listener) remoteSharingRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if !l.desktop || session.principal.Role != "owner" {
		problem(w, 403, "Trusted desktop owner access required")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Sharing settings do not accept query parameters")
		return
	}
	if r.URL.Path == "/api/v1/desktop/browser/sharing/certificate" {
		if r.Method != http.MethodGet {
			problem(w, 405, "GET required")
			return
		}
		l.host.opMu.Lock()
		identity, err := readSharingIdentity(filepath.Join(l.host.root, "remote-sharing-identity.pem"))
		l.host.opMu.Unlock()
		if err != nil {
			problem(w, 409, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", `attachment; filename="piclib-certificate.pem"`)
		w.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: identity.Certificate[0]}))
		return
	}
	var out RemoteSharingDTO
	var err error
	switch r.Method {
	case http.MethodGet:
		l.host.opMu.Lock()
		out, err = l.host.sharingSettings()
		l.host.opMu.Unlock()
	case http.MethodPost:
		var input RemoteSharingCommand
		if !decode(w, r, &input) {
			return
		}
		out, err = l.host.configureRemoteSharing(input)
	default:
		problem(w, 405, "GET or POST required")
		return
	}
	if err != nil {
		problem(w, 409, err.Error())
		return
	}
	reply(w, 200, out)
}
