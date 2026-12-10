//go:build windows

package cmd

import (
	"errors"
	"strings"
	"testing"
)

// On Windows doctor cannot tell whether a directory accepts writes without
// writing, so the directory checks pass and say write access was not checked,
// rather than failing a folder such as Documents whose read-only attribute
// Explorer set.
func TestDoctorWindowsWriteAccessNotChecked(t *testing.T) {
	dir := t.TempDir()
	if err := canCreateIn(dir); !errors.Is(err, errWriteAccessNotChecked) {
		t.Fatalf("canCreateIn = %v, want errWriteAccessNotChecked", err)
	}

	check := doctorCheckBinariesPath(dir)
	if check.Status != doctorOK || !strings.Contains(check.Detail, "write access not checked") {
		t.Errorf("binaries-path: got [%s] %q", check.Status, check.Detail)
	}

	doctorEnv(t)
	check = doctorCheckWriteDirectory()
	if check.Status != doctorOK || !strings.Contains(check.Detail, "write access not checked") {
		t.Errorf("write-directory: got [%s] %q", check.Status, check.Detail)
	}
}
