//go:build windows

package common

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	sleepMode = "--spm-test-sleep"
	startMode = "--spm-test-start-outside-job"
)

// The test binary also acts as the processes the job tests start: a caller
// that runs StartOutsideJob, and the long-running process it starts.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == sleepMode {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == startMode {
		// Wait until the test has put this process in its job.
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		cmd, insideJob, err := startSleeper()
		if err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Println(cmd.Process.Pid, insideJob)
		_ = cmd.Process.Release()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startSleeper() (*exec.Cmd, bool, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, false, err
	}
	return StartOutsideJob(func() *exec.Cmd {
		cmd := exec.Command(executable, sleepMode)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: DetachedFlags, HideWindow: true}
		return cmd
	})
}

func TestStartOutsideJobLeavesAJobThatAllowsIt(t *testing.T) {
	skipIfOwnJobForbidsBreakaway(t)
	job, pid, insideJob := startInJob(t, windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK)
	if insideJob {
		t.Fatal("StartOutsideJob reported staying in a job that allows breakaway")
	}
	if inJob(t, job, pid) {
		t.Fatalf("process %d is still in the caller's job", pid)
	}
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if !ProcessAlive(pid) {
		t.Fatalf("process %d did not survive the termination of the caller's job", pid)
	}
}

func TestStartOutsideJobStartsInAJobThatForbidsIt(t *testing.T) {
	job, pid, insideJob := startInJob(t, 0)
	if !insideJob {
		t.Fatal("StartOutsideJob did not report staying in a job that forbids breakaway")
	}
	if !inJob(t, job, pid) {
		t.Fatalf("process %d left a job that forbids breakaway", pid)
	}
}

// skipIfOwnJobForbidsBreakaway skips when the test itself runs in a job that
// does not allow breakaway (some CI runners): no child can leave it then.
func skipIfOwnJobForbidsBreakaway(t *testing.T) {
	t.Helper()
	cmd, insideJob, err := startSleeper()
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	if insideJob {
		t.Skip("the test runs in a job that does not allow breakaway")
	}
}

// startInJob runs a caller in a new job with limitFlags, has it start a
// process with StartOutsideJob, and returns the job, that process's ID and
// whether StartOutsideJob reported it stayed in the caller's job.
func startInJob(t *testing.T, limitFlags uint32) (windows.Handle, int, bool) {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
	})
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = limitFlags
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	caller := exec.Command(executable, startMode)
	caller.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdin, err := caller.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := caller.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = caller.Process.Kill()
		_ = caller.Wait()
	})
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(caller.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read the caller's report: %v", err)
	}
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] == "error" {
		t.Fatalf("caller reported %q", line)
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatalf("caller reported %q", line)
	}
	t.Cleanup(func() { killPID(pid) })
	return job, pid, fields[1] == "true"
}

var procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

func inJob(t *testing.T, job windows.Handle, pid int) bool {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	var result int32
	if ok, _, err := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result))); ok == 0 {
		t.Fatal(err)
	}
	return result != 0
}

func killPID(pid int) {
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(process)
	_ = windows.TerminateProcess(process, 1)
}
