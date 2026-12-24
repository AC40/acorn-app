package voice

import "syscall"

// procAttr puts the child in its own process group and stops it when the
// server dies.
func procAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
