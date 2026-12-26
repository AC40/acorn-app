package addresses

import (
	"net/netip"
	"strings"
	"testing"
)

func TestList(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("100.101.2.3"), netip.MustParseAddr("8.8.4.4")}
	for _, c := range []struct{ name, listen, public, want string }{
		{"all networks", ":7777", "", "http://192.168.1.20:7777 home, http://100.101.2.3:7777 tailscale"},
		{"with a domain", "0.0.0.0:7777", "https://acorn.example.com/", "https://acorn.example.com internet, http://192.168.1.20:7777 home, http://100.101.2.3:7777 tailscale"},
		{"the same twice", ":7777", "http://192.168.1.20:7777", "http://192.168.1.20:7777 home, http://100.101.2.3:7777 tailscale"},
		{"behind a proxy", "127.0.0.1:7777", "https://acorn.example.com", "https://acorn.example.com internet"},
		{"localhost by name", "localhost:7777", "http://localhost:7777", ""},
		{"one network", "100.101.2.3:80", "http://oak.tail1.ts.net", "http://oak.tail1.ts.net tailscale, http://100.101.2.3:80 tailscale"},
		{"a home name", "127.0.0.1:7777", "http://oak.local:7777", "http://oak.local:7777 home"},
		{"nonsense", "", "ftp://x", ""},
	} {
		var got []string
		for _, a := range list(c.listen, c.public, ips) {
			got = append(got, a.URL+" "+string(a.Kind))
		}
		if s := strings.Join(got, ", "); s != c.want {
			t.Errorf("%s:\n  is   %s\n  want %s", c.name, s, c.want)
		}
	}
	many := []netip.Addr{}
	for i := range 2 * most {
		many = append(many, netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 1)}))
	}
	if got := list(":1", "https://acorn.example.com", many); len(got) != most || got[0].Kind != Internet {
		t.Errorf("%+v", got)
	}
}
