package linkpreview

import (
	"context"
	"net/netip"
	"syscall"
)

func DialPublic(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !allowAddr(ap.Addr()) {
		return ErrBlocked
	}
	return nil
}
