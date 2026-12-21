//go:build windows

package cmd

// canCreateIn cannot tell on Windows whether dir accepts new files without
// writing to it. The read-only attribute is no guide: Windows ignores it on
// directories, and Explorer sets it on customized folders such as Documents
// and Desktop, which accept writes. Access is decided by ACLs, which only a
// write would test, and doctor writes nothing. So it reports
// errWriteAccessNotChecked, and the checks say so instead of failing.
func canCreateIn(string) error {
	return errWriteAccessNotChecked
}

// canSearch reports errWriteAccessNotChecked, as canCreateIn does: access is
// decided by ACLs, which only trying would test.
func canSearch(string) error {
	return errWriteAccessNotChecked
}
