package main

import "testing"

// "tailscale status" still knows the name when Tailscale is off. No phone
// reaches the machine by it then.
func TestTailscaleNameOnlyWhenConnected(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for online, want := range map[string]string{"true": "box.tail1.ts.net", "false": ""} {
		program(t, bin, "tailscale", `echo '{"Self": {"DNSName": "box.tail1.ts.net.", "Online": `+online+`}}'`)
		if got := tailscaleDNSName(); got != want {
			t.Errorf("online %s: %q, want %q", online, got, want)
		}
	}
}
