//go:build unix

package cmd

import "syscall"

// POSIX access(2) modes; the values are the same on every Unix.
const (
	accessExecute = 0x1
	accessWrite   = 0x2
)

// canCreateIn reports whether the current user may create files in dir,
// without creating one: access(2) checks write and search permission on the
// directory, as creating a file there needs both.
func canCreateIn(dir string) error {
	return syscall.Access(dir, accessWrite|accessExecute)
}

// canSearch reports whether the current user may reach entries in dir, which
// needs search permission on it.
func canSearch(dir string) error {
	return syscall.Access(dir, accessExecute)
}
