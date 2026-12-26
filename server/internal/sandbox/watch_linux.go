package sandbox

import (
	"context"
	"encoding/binary"
	"os"
	"strings"
	"syscall"
)

// watchNames tells changed at once when an entry with one of the names changes
// in the folders that the returned function gets. The clock in RunSignIns finds
// it a moment later when this does not work.
func watchNames(ctx context.Context, changed chan<- struct{}, name func(string) bool) func(folders []string) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return func([]string) {}
	}
	f := os.NewFile(uintptr(fd), "inotify")
	context.AfterFunc(ctx, func() { f.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			hit := false
			for b := buf[:n]; len(b) >= syscall.SizeofInotifyEvent; {
				end := syscall.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(b[12:]))
				if end > len(b) {
					break
				}
				hit = hit || name(strings.TrimRight(string(b[syscall.SizeofInotifyEvent:end]), "\x00"))
				b = b[end:]
			}
			if hit {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		}
	}()
	return func(folders []string) {
		conn, err := f.SyscallConn()
		if err != nil {
			return
		}
		_ = conn.Control(func(fd uintptr) {
			for _, p := range folders { // the same folder again changes nothing
				_, _ = syscall.InotifyAddWatch(int(fd), p, syscall.IN_CREATE|syscall.IN_CLOSE_WRITE|syscall.IN_MOVED_TO|syscall.IN_DELETE)
			}
		})
	}
}
