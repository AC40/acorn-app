package linkpreview

import (
	"context"
	"net/netip"
	"syscall"
)

// DialPublic is the ControlContext of a net.Dialer that must only reach the
// public internet, on any port. Like guard.control it sees the address that
// is really dialled.
func DialPublic(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !allowAddr(ap.Addr()) {
		return ErrBlocked
	}
	return nil
}
