package runtimehost

import (
	"net"
	"reflect"
	"strings"
	"testing"
)

func TestParseHardwarePorts(t *testing.T) {
	t.Parallel()
	got := parseHardwarePorts("Hardware Port: Wi-Fi\nDevice: en0\nEthernet Address: ignored\n\nHardware Port: Ethernet Adapter (en7)\nDevice: en7\n\nHardware Port: Thunderbolt Bridge\nDevice: bridge0\nVLAN Configurations\nDevice: orphan\n")
	want := map[string]string{"en0": "Wi-Fi", "en7": "Ethernet Adapter", "bridge0": "Thunderbolt Bridge"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hardware descriptions = %v, want %v", got, want)
	}
}

func TestParseLinkDescriptions(t *testing.T) {
	t.Parallel()
	got, err := parseLinkDescriptions([]byte(`[
		{"ifname":"enp1s0","link_type":"ether"},
		{"ifname":"vpn0","linkinfo":{"info_kind":"wireguard"}},
		{"ifname":"private0","linkinfo":{"info_kind":"tun","info_data":{"type":"tap"}}},
		{"ifname":"mesh0","linkinfo":{"info_kind":"vxlan"}},
		{"ifname":"custom0","linkinfo":{"info_kind":"futuretype","info_data":{"type":42}}},
		{"ifname":"br0","linkinfo":{"info_kind":"bridge"}}
	]`))
	want := map[string]string{"enp1s0": "Ethernet", "vpn0": "WireGuard tunnel", "private0": "TAP tunnel", "mesh0": "VXLAN tunnel", "custom0": "futuretype interface", "br0": "Bridge"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("link descriptions = %v, %v; want %v", got, err, want)
	}
	if _, err := parseLinkDescriptions([]byte("not JSON")); err == nil {
		t.Fatal("invalid link metadata was accepted")
	}
}

func TestSharingInterfaceType(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, device, supplied, want string
		flags                        net.Flags
	}{
		{name: "macOS hardware lookup", device: "en0", supplied: "Wi-Fi", want: "Wi-Fi"},
		{name: "macOS tunnel", device: "utun4", want: "Tunnel"},
		{name: "TUN", device: "tun0", want: "TUN tunnel"},
		{name: "TAP", device: "tap0", want: "TAP tunnel"},
		{name: "WireGuard", device: "wg0", want: "WireGuard tunnel"},
		{name: "IPsec", device: "ipsec0", want: "IPsec tunnel"},
		{name: "PPP", device: "ppp0", want: "PPP tunnel"},
		{name: "queried tunnel overrides name hint", device: "tun0", supplied: "WireGuard tunnel", want: "WireGuard tunnel"},
		{name: "point to point", device: "custom0", flags: net.FlagPointToPoint, want: "Point-to-point tunnel"},
		{name: "unknown", device: "custom0", want: "Network interface"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := sharingInterfaceType(net.Interface{Name: test.device, Flags: test.flags}, test.supplied)
			if got != test.want {
				t.Fatalf("description = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSharingAdapterOptions(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, cidr, want string
		flags            net.Flags
	}{
		{name: "Wi-Fi", cidr: "192.0.2.4/24", flags: net.FlagUp, want: "Wi-Fi (en0: 192.0.2.4)"},
		{name: "IPv6", cidr: "fd00::4/64", flags: net.FlagUp, want: "Wi-Fi (en0: fd00::4)"},
		{name: "loopback adapter", cidr: "192.0.2.4/24", flags: net.FlagUp | net.FlagLoopback},
		{name: "loopback address", cidr: "127.0.0.2/8", flags: net.FlagUp},
		{name: "IPv6 loopback", cidr: "::1/128", flags: net.FlagUp},
		{name: "offline", cidr: "192.0.2.4/24"},
		{name: "unspecified", cidr: "0.0.0.0/0", flags: net.FlagUp},
		{name: "multicast", cidr: "224.0.0.1/24", flags: net.FlagUp},
		{name: "link local", cidr: "fe80::4/64", flags: net.FlagUp},
	} {
		t.Run(test.name, func(t *testing.T) {
			ip, subnet, err := net.ParseCIDR(test.cidr)
			if err != nil {
				t.Fatal(err)
			}
			subnet.IP = ip
			adapter := net.Interface{Name: "en0", Flags: test.flags}
			got := sharingAdapterOptions(adapter, []net.Addr{subnet}, "Wi-Fi")
			if test.want == "" {
				if len(got) != 0 {
					t.Fatal("unshareable address was advertised", got)
				}
				return
			}
			if len(got) != 1 || got[0].Label != test.want || got[0].address != ip.String() || !strings.HasPrefix(got[0].ID, "adapter-") {
				t.Fatal(got)
			}
			renamed := sharingAdapterOptions(adapter, []net.Addr{subnet}, "Different description")
			if renamed[0].ID != got[0].ID {
				t.Fatal("description change invalidated a saved interface selection")
			}
		})
	}
}
