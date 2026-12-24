package remote

import (
	"cmp"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type adapter struct {
	name, about string
	gateway     bool // leads somewhere, so it is not just a cable between two devices
	metric      uint32
	ips         []string
}

// Addresses lists this computer's addresses on local networks, the one a phone
// most likely shares first.
func Addresses() []string { return rank(adapters()) }

func rank(all []adapter) []string {
	all = slices.DeleteFunc(slices.Clone(all), func(a adapter) bool { return virtual(a.name + " " + a.about) })
	slices.SortStableFunc(all, func(a, b adapter) int {
		if a.gateway != b.gateway {
			if a.gateway {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.metric, b.metric) // lower is what Windows prefers
	})
	var out []string
	for _, a := range all {
		out = append(out, a.ips...)
	}
	return out
}

// virtual recognises networks that no phone is on: virtual machines and VPNs.
// A VPN is often the preferred way out, so asking Windows for that way alone
// would give an address the phone cannot reach.
func virtual(name string) bool {
	name = strings.ToLower(name)
	for _, s := range []string{"vethernet", "hyper-v", "vmware", "virtualbox", "wsl", "docker", "tailscale", "zerotier", "wireguard", "openvpn", "tap-", "tun", "vpn"} {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}

func adapters() []adapter {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(32 << 10)
	for range 4 {
		buf := make([]uint64, size/8+1) // aligned for the structures inside
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		var out []adapter
		for a := first; a != nil; a = a.Next {
			const ethernet, wifi = 6, 71
			if a.OperStatus != windows.IfOperStatusUp || (a.IfType != ethernet && a.IfType != wifi) {
				continue
			}
			d := adapter{name: windows.UTF16PtrToString(a.FriendlyName), about: windows.UTF16PtrToString(a.Description), gateway: a.FirstGatewayAddress != nil, metric: a.Ipv4Metric}
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				if ip := u.Address.IP(); ip != nil && ip.To4() != nil && ip.IsPrivate() {
					d.ips = append(d.ips, ip.String())
				}
			}
			out = append(out, d)
		}
		return out
	}
	return nil
}
