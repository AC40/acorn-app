// Package addresses finds out under which addresses paired apps can reach this
// server, so that they still find it from another network.
package addresses

import (
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
)

// Kind says where an address works from.
type Kind string

// Kinds.
const (
	Home      Kind = "home"      // the same network
	Tailscale Kind = "tailscale" // the user's tailnet
	Internet  Kind = "internet"
)

// Address is one way to this server.
type Address struct {
	URL  string `json:"url"`
	Kind Kind   `json:"kind"`
}

// most bounds the list: apps try them all when the last one does not answer.
const most = 8

// List is what this machine knows: the address the user has set, and the ones
// of its networks. An address on the open internet without https is only there
// when the user has set it.
func List(listen, public string) []Address {
	var ips []netip.Addr
	if os.Getenv("ACORN_IN_IMAGE") == "" { // the networks of a container are not those of its machine
		ips = localIPs()
	}
	return list(listen, public, ips)
}

func list(listen, public string, ips []netip.Addr) []Address {
	out := []Address{}
	add := func(u string, kind Kind) {
		if len(out) < most && !slices.ContainsFunc(out, func(a Address) bool { return a.URL == u }) {
			out = append(out, Address{u, kind})
		}
	}
	if u, err := url.Parse(strings.TrimRight(strings.TrimSpace(public), "/")); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		if kind := kindOfHost(u.Hostname()); kind != "" {
			add(u.String(), kind)
		}
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return out
	}
	// It listens on one address only, or on all of them.
	if only, err := netip.ParseAddr(host); err == nil && !only.IsUnspecified() {
		ips = []netip.Addr{only}
	} else if host != "" && err != nil {
		return out // a name, such as localhost
	}
	for _, ip := range ips {
		if kind := kindOf(ip); kind == Home || kind == Tailscale {
			add("http://"+net.JoinHostPort(ip.String(), port), kind)
		}
	}
	return out
}

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// kindOf is "" for an address of this machine only.
func kindOf(ip netip.Addr) Kind {
	switch ip = ip.Unmap(); {
	case ip.IsLoopback(), ip.IsUnspecified(), ip.IsLinkLocalUnicast(), ip.IsMulticast():
		return ""
	case tailnet.Contains(ip):
		return Tailscale
	case ip.IsPrivate():
		return Home
	}
	return Internet
}

func kindOfHost(host string) Kind {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return kindOf(ip)
	}
	switch {
	case host == "" || host == "localhost":
		return ""
	case strings.HasSuffix(host, ".ts.net"):
		return Tailscale
	case strings.HasSuffix(host, ".local"), !strings.Contains(host, "."):
		return Home
	}
	return Internet
}

// localIPs are the IPv4 addresses of the real networks: those of containers
// and virtual machines lead nowhere from outside.
func localIPs() []netip.Addr {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || isVirtual(i.Name) {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap().Is4() {
					out = append(out, ip.Unmap())
				}
			}
		}
	}
	return out
}

func isVirtual(name string) bool {
	return slices.ContainsFunc([]string{"docker", "br-", "veth", "virbr", "podman", "cni", "flannel", "cali", "lxc", "lxd", "vmnet", "vboxnet", "bridge"},
		func(p string) bool { return strings.HasPrefix(name, p) })
}
