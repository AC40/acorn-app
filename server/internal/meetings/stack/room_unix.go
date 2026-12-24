//go:build unix

package stack

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func roomFor(dir string, need uint64) error {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return nil
	}
	if free := uint64(st.Bavail) * uint64(st.Bsize); free < need {
		return fmt.Errorf("the disk has %d GB free, and the setup needs about %d GB while it builds. Make room and try again", free>>30, need>>30)
	}
	return nil
}
