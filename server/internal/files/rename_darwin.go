package files

import "golang.org/x/sys/unix"

// renameNew renames only when nothing has the new name yet (else EEXIST).
func renameNew(fromDir int, from string, toDir int, to string) error {
	return unix.RenameatxNp(fromDir, from, toDir, to, unix.RENAME_EXCL)
}
