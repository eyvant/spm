//go:build linux

package supervisor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for spm-supervisor, which re-runs
// its own executable to start the log writer; the environment variable
// passes down to that run.
func TestMain(m *testing.M) {
	if os.Getenv("SPM_TEST_SUPERVISOR") == "1" {
		if err := Main(os.Args[1:], os.Stdout, os.Stderr); err != nil {
			var status ExitStatus
			if errors.As(err, &status) {
				os.Exit(status.Code)
			}
			os.Stderr.WriteString("spm-supervisor: " + err.Error() + "\n")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func supervisorCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), "SPM_TEST_SUPERVISOR=1")
	return cmd
}

// waitForLog waits until the writer has put want into the log; it writes
// on its own after the command has exited.
func waitForLog(t *testing.T, path, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), want) || time.Now().After(deadline) {
			return string(data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	var exitErr *exec.ExitError
	if err == nil {
		return 0
	}
	if !errors.As(err, &exitErr) {
		t.Fatalf("run: %v", err)
	}
	return exitErr.ExitCode()
}

// The command replaces spm-supervisor systemd: it keeps its PID and its exit status, and
// both of its output streams reach the log.
func TestLogExecKeepsPIDAndExitStatus(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "service.log")
	pidPath := filepath.Join(dir, "pid")
	cmd := supervisorCommand(t, "systemd", "--log", logPath, "--", "/bin/sh", "-c", "echo $$ > "+pidPath+"; echo out; echo err >&2; exit 3")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	code := exitCode(t, cmd.Wait())
	if code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
	pid, _ := os.ReadFile(pidPath)
	if got := strings.TrimSpace(string(pid)); got != strconv.Itoa(cmd.Process.Pid) {
		t.Errorf("command ran as PID %s, want the PID it was started with %d", got, cmd.Process.Pid)
	}
	got := waitForLog(t, logPath, "err")
	if !strings.Contains(got, "out\n") || !strings.Contains(got, "err\n") {
		t.Errorf("log = %q, want both streams", got)
	}
}

// Output larger than --max-bytes rotates into numbered backups, and no more
// than --backups of them are kept; those after .1 are compressed.
func TestLogExecRotates(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "service.log")
	script := `i=0; while [ $i -lt 400 ]; do echo "line $i 0123456789012345678901234567890123456789"; i=$((i+1)); done`
	cmd := supervisorCommand(t, "systemd", "--log", logPath, "--max-bytes", "4096", "--backups", "2", "--", "/bin/sh", "-c", script)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	waitForLog(t, logPath, "line 399")
	// The detached writer compresses .2 in the background, and before it
	// exits.
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, gzErr := os.Stat(logPath + ".2.gz")
		_, plainErr := os.Stat(logPath + ".2")
		if gzErr == nil && os.IsNotExist(plainErr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf(".2 was not compressed: %v, %v", gzErr, plainErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, name := range []string{logPath, logPath + ".1", logPath + ".2.gz"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if info.Size() > 4096 {
			t.Errorf("%s is %d bytes, over the 4096 limit", name, info.Size())
		}
	}
	for _, name := range []string{logPath + ".3", logPath + ".3.gz"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("a third backup was kept: %v", err)
		}
	}
}

// A command that cannot be found fails before anything starts.
func TestLogExecMissingCommand(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "service.log")
	output, err := supervisorCommand(t, "systemd", "--log", logPath, "--", "/nonexistent/command").CombinedOutput()
	if exitCode(t, err) == 0 || !strings.Contains(string(output), "/nonexistent/command") {
		t.Errorf("missing command: err=%v output=%q", err, output)
	}
}
