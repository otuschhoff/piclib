package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func sharingInterfaceDescriptions(adapters []net.Interface) map[string]string {
	descriptions := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		data, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", "-listallhardwareports").Output()
		if err != nil {
			slog.Warn("network hardware descriptions unavailable; using interface type hints", "error", err)
		} else {
			descriptions = parseHardwarePorts(string(data))
		}
	case "linux":
		if command, err := exec.LookPath("ip"); err == nil {
			data, err := exec.CommandContext(ctx, command, "-j", "-details", "link", "show").Output()
			if err == nil {
				descriptions, err = parseLinkDescriptions(data)
			}
			if err != nil {
				slog.Warn("network link descriptions unavailable; using interface type hints", "error", err)
			}
		} else if !errors.Is(err, exec.ErrNotFound) {
			slog.Warn("look up network link inspection tool", "error", err)
		}
		for _, adapter := range adapters {
			if _, err := os.Stat(filepath.Join("/sys/class/net", adapter.Name, "wireless")); err == nil {
				descriptions[adapter.Name] = "Wi-Fi"
			} else if !os.IsNotExist(err) {
				slog.Warn("inspect wireless interface type", "interface", adapter.Name, "error", err)
			}
		}
	}
	return descriptions
}

func parseHardwarePorts(data string) map[string]string {
	descriptions := map[string]string{}
	var hardware string
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "Hardware Port:"); ok {
			hardware = strings.TrimSpace(value)
		} else if device, ok := strings.CutPrefix(line, "Device:"); ok && hardware != "" {
			device = strings.TrimSpace(device)
			descriptions[device] = strings.TrimSuffix(hardware, " ("+device+")")
			hardware = ""
		}
	}
	return descriptions
}

func parseLinkDescriptions(data []byte) (map[string]string, error) {
	var links []struct {
		Name     string `json:"ifname"`
		LinkType string `json:"link_type"`
		Info     struct {
			Kind string          `json:"info_kind"`
			Data json.RawMessage `json:"info_data"`
		} `json:"linkinfo"`
	}
	if err := json.Unmarshal(data, &links); err != nil {
		return map[string]string{}, fmt.Errorf("decode network link types: %w", err)
	}
	kinds := map[string]string{
		"wireguard": "WireGuard tunnel", "tun": "TUN tunnel", "tap": "TAP tunnel",
		"gre": "GRE tunnel", "gretap": "GRE TAP tunnel", "ip6gre": "IPv6 GRE tunnel",
		"ipip": "IPv4 tunnel", "ip6tnl": "IPv6 tunnel", "sit": "IPv6-in-IPv4 tunnel",
		"xfrm": "IPsec tunnel", "vti": "IPsec tunnel", "vti6": "IPv6 IPsec tunnel",
		"vxlan": "VXLAN tunnel", "geneve": "Geneve tunnel",
		"bridge": "Bridge", "veth": "Virtual Ethernet", "bond": "Bond",
		"vlan": "VLAN", "macvlan": "MAC VLAN", "macvtap": "MAC TAP", "dummy": "Virtual interface",
	}
	descriptions := map[string]string{}
	for _, link := range links {
		if description := kinds[link.Info.Kind]; description != "" {
			if link.Info.Kind == "tun" && len(link.Info.Data) != 0 {
				var tun struct {
					Type string `json:"type"`
				}
				if err := json.Unmarshal(link.Info.Data, &tun); err != nil {
					return descriptions, fmt.Errorf("decode tunnel type for %s: %w", link.Name, err)
				}
				if tun.Type == "tap" {
					description = "TAP tunnel"
				}
			}
			descriptions[link.Name] = description
		} else if link.Info.Kind != "" {
			descriptions[link.Name] = link.Info.Kind + " interface"
		} else if link.LinkType == "ether" {
			descriptions[link.Name] = "Ethernet"
		}
	}
	return descriptions, nil
}

func sharingInterfaceType(adapter net.Interface, description string) string {
	if description != "" {
		return description
	}
	for _, hint := range []struct{ prefix, description string }{
		{"utun", "Tunnel"}, {"tun", "TUN tunnel"}, {"tap", "TAP tunnel"},
		{"wg", "WireGuard tunnel"}, {"ipsec", "IPsec tunnel"}, {"ppp", "PPP tunnel"},
		{"gif", "Generic IP tunnel"}, {"stf", "6to4 tunnel"}, {"gre", "GRE tunnel"},
		{"bridge", "Bridge"}, {"br-", "Bridge"}, {"veth", "Virtual Ethernet"},
		{"wlan", "Wi-Fi"}, {"wlp", "Wi-Fi"}, {"eth", "Ethernet"},
	} {
		if strings.HasPrefix(adapter.Name, hint.prefix) {
			return hint.description
		}
	}
	if adapter.Flags&net.FlagPointToPoint != 0 {
		return "Point-to-point tunnel"
	}
	return "Network interface"
}

func sharingAdapterOptions(adapter net.Interface, addresses []net.Addr, description string) []sharingInterface {
	if adapter.Flags&net.FlagUp == 0 || adapter.Flags&net.FlagLoopback != 0 {
		return nil
	}
	var out []sharingInterface
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			continue
		}
		sum := sha256.Sum256([]byte(adapter.Name + "\x00" + ip.String()))
		out = append(out, sharingInterface{RemoteInterfaceDTO{
			"adapter-" + hex.EncodeToString(sum[:12]), fmt.Sprintf("%s (%s: %s)", sharingInterfaceType(adapter, description), adapter.Name, ip),
		}, ip.String()})
	}
	return out
}
