//go:build unix

package meetings

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// roomLeft makes sure that a file fits and leaves a gigabyte free.
func roomLeft(dir string, need int64) error {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return nil
	}
	free := int64(st.Bavail) * int64(st.Bsize) //nolint:unconvert // differs between systems
	if free < need+1<<30 {
		return fault(507, "disk_full", "The disk of the server is nearly full.", fmt.Sprintf("%.1f GB are free. Make room, then try again.", float64(free)/(1<<30)))
	}
	return nil
}
