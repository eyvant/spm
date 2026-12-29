//go:build windows

// Package wintest helps the tests of the Windows runtime.
package wintest

import (
	"testing"

	"golang.org/x/sys/windows"
)

// WithoutDebugPrivilege has the test run without the privilege to open any
// process whatever its permissions say, which an administrator's processes
// hold, such as those of CI.
func WithoutDebugPrivilege(t *testing.T) {
	t.Helper()
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		t.Fatal(err)
	}
	debug := windows.Tokenprivileges{PrivilegeCount: 1}
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeDebugPrivilege"), &debug.Privileges[0].Luid); err != nil {
		t.Fatal(err)
	}
	// What it was comes back, with no privilege in it where none changed.
	var before windows.Tokenprivileges
	var size uint32
	if err := windows.AdjustTokenPrivileges(token, false, &debug, 16, &before, &size); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if before.PrivilegeCount > 0 {
			_ = windows.AdjustTokenPrivileges(token, false, &before, 0, nil, nil)
		}
		_ = token.Close()
	})
}
