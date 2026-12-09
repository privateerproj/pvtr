//go:build windows

package cmd

import (
	"errors"
	"os"
)

// canCreateIn reports whether dir looks writable without writing to it. On
// Windows that is only the read-only attribute; ACLs are not checked, so a
// directory that passes may still refuse a write.
func canCreateIn(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o200 == 0 {
		return errors.New("the directory is read-only")
	}
	return nil
}
