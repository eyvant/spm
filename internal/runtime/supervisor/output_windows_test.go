//go:build windows

package supervisor

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsJobAppliesNativeCPURate(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := Layout{Root: t.TempDir()}
	config := Config{Command: []string{executable, "--spm-test-handoff-child"}, Cwd: l.Root, JobCPURate: 2500}
	child, _, err := startChild(l, "cpu", config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		child.kill()
		<-child.done
		child.close()
	}()
	var info [2]uint32
	if err := windows.QueryInformationJobObject(child.job, windows.JobObjectCpuRateControlInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		t.Fatal(err)
	}
	if info != [2]uint32{0x5, config.JobCPURate} {
		t.Fatalf("native job CPU flags and rate = %v", info)
	}
}

func TestWindowsJobEnforcesMaxMemory(t *testing.T) {
	if os.Getenv("SPM_TEST_JOB_MEMORY_CHILD") == "1" {
		const flags = windows.MEM_COMMIT | windows.MEM_RESERVE
		small, err := windows.VirtualAlloc(0, 4096, flags, windows.PAGE_READWRITE)
		if err != nil {
			t.Fatalf("small allocation: %v", err)
		}
		_ = windows.VirtualFree(small, 0, windows.MEM_RELEASE)
		large, err := windows.VirtualAlloc(0, 512<<20, flags, windows.PAGE_READWRITE)
		if err == nil {
			_ = windows.VirtualFree(large, 0, windows.MEM_RELEASE)
			t.Fatal("allocation above the job limit succeeded")
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := Layout{Root: t.TempDir()}
	config := Config{
		Command: []string{executable, "-test.run=^TestWindowsJobEnforcesMaxMemory$"},
		Cwd:     l.Root, Env: []string{"SPM_TEST_JOB_MEMORY_CHILD=1"}, MaxMemory: "256M",
	}
	started, _, err := startChild(l, "memory", config)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	started.startPump(&output)
	select {
	case code := <-started.done:
		started.close()
		if code != 0 {
			t.Fatalf("memory probe exited with %d: %s", code, output.String())
		}
	case <-time.After(10 * time.Second):
		started.kill()
		<-started.done
		started.close()
		t.Fatal("memory probe did not finish")
	}
}

// A process that prints and exits at once must not lose its output: the
// pipe can still look empty for a moment after the exit is reported.
func TestOutputOfShortLivedProcessIsKept(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	config := Config{Command: []string{"cmd.exe", "/d", "/c", "echo service-output& exit 0"}, Cwd: l.Root}
	for attempt := 0; attempt < 5; attempt++ {
		started, _, err := startChild(l, "short", config)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		started.startPump(&output)
		<-started.done
		started.close()
		if strings.TrimSpace(output.String()) != "service-output" {
			t.Fatalf("attempt %d: output = %q", attempt, output.String())
		}
	}
}

// Stopping the copy leaves nothing in flight, and copying resumes where it
// stopped, as a supervisor handoff requires.
func TestOutputPumpStopsAndResumes(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	config := Config{Command: []string{"cmd.exe", "/d", "/c", "for /l %i in (1,1,40) do @echo line %i& ping -n 1 -w 10 127.0.0.1 >nul"}, Cwd: l.Root}
	started, _, err := startChild(l, "lines", config)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	started.startPump(&output)
	started.stopPump()
	started.startPump(nil)
	<-started.done
	started.close()
	for _, want := range []string{"line 1\r\n", "line 20\r\n", "line 40\r\n"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("output is missing %q:\n%s", want, output.String())
		}
	}
	if got := strings.Count(output.String(), "line "); got != 40 {
		t.Fatalf("got %d lines, want 40:\n%s", got, output.String())
	}
}
