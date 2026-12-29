//go:build windows

package common

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/eyvant/spm/internal/runtime/wintest"
)

// An elevated process does not let the same user's ordinary processes open
// it. It runs all the same: taking it for gone has the recovery task start a
// second supervisor beside it.
func TestProcessAliveWithoutPermissionToOpenIt(t *testing.T) {
	wintest.WithoutDebugPrivilege(t)
	// No entries: nobody may open the process.
	descriptor, err := windows.SecurityDescriptorFromString("D:")
	if err != nil {
		t.Fatal(err)
	}
	attributes := &syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(descriptor))}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	cmd := exec.Command("cmd.exe", "/d", "/c", "pause")
	cmd.SysProcAttr = &syscall.SysProcAttr{ProcessAttributes: attributes}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
		windows.CloseHandle(handle)
		t.Error("the process can be opened, so this tests nothing")
	}
	if !ProcessAlive(pid) {
		t.Error("a running process that may not be opened counts as gone")
	}
	if name := ProcessName(pid); !strings.EqualFold(name, "cmd.exe") || CanOpenProcess(pid) {
		t.Errorf("ProcessName = %q, and it can be opened: %v", name, CanOpenProcess(pid))
	}
	input.Close()
	_ = cmd.Wait()
	_ = cmd.Process.Release()
	if ProcessAlive(pid) {
		t.Error("the process ended and still counts as running")
	}
}
