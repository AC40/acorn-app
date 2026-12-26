package voice

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"

	"acorn/internal/tailscale"
)

// livekitConfig is livekit-server's config for one machine: no Redis, RTC
// over one UDP port (and TCP as a fallback), and the address that apps
// reach this machine at as the ICE candidate.
func (s *Supervisor) livekitConfig() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by Acorn at every start; changes are lost.\n")
	fmt.Fprintf(&b, "port: %d\n", s.lkPorts.http)
	if s.domain != "" {
		fmt.Fprintf(&b, "bind_addresses: [127.0.0.1]\n") // apps come in through the server's https
	}
	fmt.Fprintf(&b, "log_level: info\n")
	fmt.Fprintf(&b, "rtc:\n")
	fmt.Fprintf(&b, "  tcp_port: %d\n", s.lkPorts.tcp)
	fmt.Fprintf(&b, "  udp_port: %d\n", s.lkPorts.udp)
	if s.nodeIP != "" {
		fmt.Fprintf(&b, "  node_ip: %s\n", s.nodeIP)
		fmt.Fprintf(&b, "  use_external_ip: false\n")
	} else {
		fmt.Fprintf(&b, "  use_external_ip: true\n")
	}
	fmt.Fprintf(&b, "keys:\n  %s: %s\n", s.lk.APIKey, s.lk.APISecret)
	fmt.Fprintf(&b, "room:\n  empty_timeout: 60\n  departure_timeout: 10\n")
	return b.String()
}

// nodeIP is the address apps use to reach this machine for audio:
// ACORN_VOICE_NODE_IP, else the address of the domain, else the Tailscale
// address, else the address of the network interface with the default route.
func nodeIP(domain string) string {
	if ip := strings.TrimSpace(os.Getenv("ACORN_VOICE_NODE_IP")); ip != "" {
		return ip
	}
	if domain != "" {
		// A cloud machine often does not know its public address itself.
		ips, _ := net.LookupIP(domain)
		for _, ip := range ips {
			if ip.To4() != nil {
				return ip.String()
			}
		}
	}
	if p := tailscale.Program(); p != "" {
		if out, err := exec.Command(p, "ip", "-4").Output(); err == nil {
			if ip := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	c, err := net.Dial("udp", "192.0.2.1:9") // no packet is sent
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}
