//go:build windows

package supervisor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func handoffLayout(t *testing.T, name string) Layout {
	t.Helper()
	root, err := os.MkdirTemp(".", ".spm-test-*")
	if err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.Abs(root)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := Layout{Root: root}
	if err := os.MkdirAll(l.ServiceDir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	config := Config{Version: StateVersion, Name: name, Cwd: root, Command: []string{executable, "--spm-test-handoff-child"}, Restart: "no", RestartSec: "1s", Enabled: true}
	data, _ := json.Marshal(config)
	if err := os.WriteFile(l.ConfigPath(name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return l
}

func startHandoffStranger(t *testing.T) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "--spm-test-handoff-child")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	return cmd
}

func superviseAsync(l Layout, name string) chan error {
	done := make(chan error, 1)
	go func() { done <- Supervise(l, name) }()
	return done
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitReturn(t *testing.T, done chan error, what string) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func alive(pid int) bool {
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	event, _ := windows.WaitForSingleObject(process, 0)
	return event == uint32(windows.WAIT_TIMEOUT)
}

func TestSupervisorHandoffKeepsProcessRunning(t *testing.T) {
	const name = "handoff"
	l := handoffLayout(t, name)
	first := superviseAsync(l, name)
	waitFor(t, "first supervisor to start the process", func() bool { s := l.ReadState(name); return s.Status == "running" && s.PID > 0 })
	pid := l.ReadState(name).PID
	started := l.ReadState(name).StartedAt

	// The CLI's part: hold the job (query access only), then ask the supervisor to detach.
	job, err := HoldJob(l, name)
	if err != nil {
		t.Fatalf("open job of a version 2 supervisor: %v", err)
	}
	if err := Detach(l, name); err != nil {
		t.Fatal(err)
	}
	waitReturn(t, first, "first supervisor to detach")
	if !alive(pid) {
		t.Fatal("detaching terminated the service process")
	}
	if s := l.ReadState(name); s.SupervisorPID != 0 || s.PID != pid {
		t.Fatalf("state after detach = %+v", s)
	}

	second := superviseAsync(l, name)
	waitFor(t, "second supervisor to adopt", func() bool { return l.ReadState(name).SupervisorPID != 0 })
	_ = windows.CloseHandle(job)
	time.Sleep(300 * time.Millisecond)
	state := l.ReadState(name)
	if state.PID != pid || !alive(pid) {
		t.Fatalf("second supervisor did not adopt process %d: %+v", pid, state)
	}
	if !state.StartedAt.Equal(started) {
		t.Fatalf("adoption reset the start time: %v, want %v", state.StartedAt, started)
	}

	// The adopted process is fully supervised: stop terminates it.
	if err := l.WriteControl(name, "stop"); err != nil {
		t.Fatal(err)
	}
	waitReturn(t, second, "second supervisor to stop")
	waitFor(t, "process to exit", func() bool { return !alive(pid) })
	if s := l.ReadState(name); s.Status != "stopped" || s.PID != 0 {
		t.Fatalf("state after stop = %+v", s)
	}
}

func TestSupervisorDetachWithoutHolderTerminatesProcess(t *testing.T) {
	// Nobody holds the job: when the detached supervisor's handle closes the
	// kill-on-close job terminates the process, as a restart would.
	const name = "orphan"
	l := handoffLayout(t, name)
	first := superviseAsync(l, name)
	waitFor(t, "process start", func() bool { s := l.ReadState(name); return s.Status == "running" && s.PID > 0 })
	pid := l.ReadState(name).PID
	if err := Detach(l, name); err != nil {
		t.Fatal(err)
	}
	waitReturn(t, first, "supervisor to detach")
	waitFor(t, "unheld process to exit", func() bool { return !alive(pid) })

	// The next supervisor finds nothing to adopt and starts a new process.
	second := superviseAsync(l, name)
	waitFor(t, "fresh start", func() bool { s := l.ReadState(name); return s.Status == "running" && s.PID > 0 && s.PID != pid })
	_ = l.WriteControl(name, "stop")
	waitReturn(t, second, "supervisor to stop")
}

func TestAdoptRejectsProcessOutsideTheJob(t *testing.T) {
	const name = "stranger"
	l := handoffLayout(t, name)
	stranger := startHandoffStranger(t)
	// A job exists under the service's name, but the PID is not in it.
	job, err := createJob(l, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if adopted, _ := adopt(l, name, stranger.Process.Pid, 0, 0); adopted != nil {
		t.Fatal("adopted a process outside the service's job")
	}
	if adopted, _ := adopt(l, name, 0, 0, 0); adopted != nil {
		t.Fatal("adopted PID 0")
	}
}

func TestJobNameScopesByRootAndNamespace(t *testing.T) {
	user := Layout{Root: `C:\Data\spm`}
	if got := user.JobName("api"); got != (Layout{Root: `c:\data\spm`}).JobName("api") || got[:6] != `Local\` {
		t.Fatalf("user job name %q", got)
	}
	if got := (Layout{Root: `C:\Data\spm`, Global: true}).JobName("api"); got[:7] != `Global\` {
		t.Fatalf("system job name %q", got)
	}
	if user.JobName("api") == (Layout{Root: `C:\Other`}).JobName("api") {
		t.Fatal("different roots share a job name")
	}
}

// A supervisor that finds a live process it cannot take over refuses to
// start rather than terminating it or starting a second one.
func TestSuperviseRefusesProcessItCannotTakeOver(t *testing.T) {
	const name = "refuse"
	l := handoffLayout(t, name)
	stranger := startHandoffStranger(t)
	job, err := createJob(l, name) // held, as during a handoff
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if err := l.WriteState(State{Version: StateVersion, Name: name, Status: "running", PID: stranger.Process.Pid}); err != nil {
		t.Fatal(err)
	}
	if err := Supervise(l, name); err == nil {
		t.Fatal("Supervise started although a process it cannot take over is waiting")
	}
	if !alive(stranger.Process.Pid) {
		t.Fatal("Supervise terminated the waiting process")
	}
	if s := l.ReadState(name); s.PID != stranger.Process.Pid {
		t.Fatalf("Supervise replaced the recorded process: %+v", s)
	}
}

// What a service starts ends with it, except what asks to leave, as spm does
// for a service that a service starts.
func TestAServicesJobLetsAServiceItStartsLeave(t *testing.T) {
	for _, limit := range []uint64{0, 1 << 28} {
		l := handoffLayout(t, "leave")
		job, err := createJob(l, "leave")
		if err != nil {
			t.Fatal(err)
		}
		if err := setJobMemoryLimit(job, limit); err != nil {
			t.Fatal(err)
		}
		if limit != 0 { // as spm v0.6.3 left it, before an upgrade
			var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
			read := func() {
				if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
					t.Fatal(err)
				}
			}
			read()
			info.BasicLimitInformation.LimitFlags &^= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
			if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
				t.Fatal(err)
			}
			if err := LetServicesLeave(l, "leave"); err != nil {
				t.Fatal(err)
			}
			read()
			if uint64(info.JobMemoryLimit) != limit {
				t.Errorf("the memory limit is now %d", info.JobMemoryLimit)
			}
		}
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		executable, _ := os.Executable()
		service := exec.Command(executable, "--spm-test-starts-services")
		service.Stdout = write
		stdin, err := service.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Start(); err != nil {
			t.Fatal(err)
		}
		_ = write.Close()
		process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(service.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.AssignProcessToJobObject(job, process); err != nil {
			t.Fatal(err)
		}
		_ = windows.CloseHandle(process)
		_ = stdin.Close() // it is in the job now
		var belongs, left int
		if _, err := fmt.Fscan(read, &belongs, &left); err != nil {
			t.Fatal(err)
		}
		_ = read.Close()
		_ = windows.CloseHandle(job)
		_ = service.Wait()
		waitFor(t, "what belongs to the service to end", func() bool { return !alive(belongs) })
		time.Sleep(200 * time.Millisecond)
		if !alive(left) {
			t.Error("the service it started ended with it")
		}
		if process, err := os.FindProcess(left); err == nil {
			_ = process.Kill()
		}
	}
}
