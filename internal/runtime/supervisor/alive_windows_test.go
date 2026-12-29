//go:build windows

package supervisor

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/eyvant/spm/internal/runtime/wintest"
)

// closedProcess runs a copy of cmd.exe under a name, which no process may
// open, as one started elevated is to the user's ordinary ones.
func closedProcess(t *testing.T, name string) int {
	t.Helper()
	program, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, program, 0o755); err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:")
	if err != nil {
		t.Fatal(err)
	}
	attributes := &syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(descriptor))}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	cmd := exec.Command(path, "/d", "/k")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{ProcessAttributes: attributes}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { input.Close(); _ = cmd.Wait() })
	return cmd.Process.Pid
}

// A service whose supervisor was started elevated is seen to run by an
// ordinary spm, so it is not started twice. A dead supervisor's ID that a
// process of someone else was given is not a supervisor.
func TestReadStateOfAnElevatedSupervisor(t *testing.T) {
	wintest.WithoutDebugPrivilege(t)
	elevated, stranger := closedProcess(t, "spm-supervisor.exe"), closedProcess(t, "other.exe")
	layout := Layout{Root: t.TempDir()}
	if err := os.MkdirAll(layout.ServiceDir("api"), 0o755); err != nil {
		t.Fatal(err)
	}
	for supervisorPID, runs := range map[int]bool{elevated: true, stranger: false} {
		if err := layout.WriteState(State{Version: StateVersion, Name: "api", Status: "running", PID: stranger, SupervisorPID: supervisorPID}); err != nil {
			t.Fatal(err)
		}
		state := layout.ReadState("api")
		if got := state.SupervisorPID > 0; got != runs {
			t.Errorf("supervisor seen: %v, want %v", got, runs)
		}
		if got := state.PID > 0 && state.Status == "running"; got != runs {
			t.Errorf("service seen running: %v, want %v", got, runs)
		}
	}
}
