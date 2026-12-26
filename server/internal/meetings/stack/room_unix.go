//go:build unix

package stack

import "golang.org/x/sys/unix"

// FreeBytes is the room that a user has left on the disk of a folder.
func FreeBytes(dir string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil //nolint:unconvert // differs between systems
}
