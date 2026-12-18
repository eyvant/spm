//go:build windows

package app

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Tests start and enable user services; the recovery task they would
// register would stay in the real Task Scheduler.
func init() { windowsUserRecoveryTask = false }

func writeUserService(t *testing.T, b *windowsBackend, name string, enabled bool, supervisorPID int) {
	t.Helper()
	config := windowsServiceConfig{Version: windowsStateVersion, Name: name, Command: []string{"service.exe"}, Cwd: b.root, Restart: "always", RestartSec: "1s", Enabled: enabled}
	if err := b.writeConfig(config); err != nil {
		t.Fatal(err)
	}
	state := windowsServiceState{Version: windowsStateVersion, Name: name, Status: "running", SupervisorPID: supervisorPID, PID: supervisorPID}
	if err := b.writeState(state); err != nil {
		t.Fatal(err)
	}
}

// deadPID returns the PID of a process that has exited.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("cmd.exe", "/d", "/c", "exit /b 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// A supervisor that exits on its own clears its PID; one that was killed
// leaves it behind, and a PID now used by another program does not count as
// a running supervisor.
func TestWindowsSupervisorGone(t *testing.T) {
	b := &windowsBackend{root: localTempDir(t), stdout: io.Discard, stderr: io.Discard}
	writeUserService(t, b, "stopped", true, 0)
	writeUserService(t, b, "killed", true, deadPID(t))
	writeUserService(t, b, "reused", true, os.Getpid())
	for name, want := range map[string]bool{"stopped": false, "killed": true, "reused": true} {
		if _, gone := b.supervisorGone(name); gone != want {
			t.Errorf("supervisorGone(%s) = %v, want %v", name, gone, want)
		}
	}
}

// Recovery starts enabled services whose supervisor was killed, records it
// in spm.log, and leaves disabled ones alone.
func TestWindowsRecoverUserServices(t *testing.T) {
	// No spm-supervisor.exe there, so starting fails after the recovery
	// has been recorded.
	t.Setenv("SPM_RUNTIME_DIR", localTempDir(t))
	b := &windowsBackend{root: localTempDir(t), stdout: io.Discard, stderr: io.Discard}
	writeUserService(t, b, "api", true, deadPID(t))
	writeUserService(t, b, "idle", false, deadPID(t))
	err := b.recoverUserServices()
	if err == nil || !strings.Contains(err.Error(), "api") || strings.Contains(err.Error(), "idle") {
		t.Fatalf("recoverUserServices() = %v, want a failure for api only", err)
	}
	log, _ := os.ReadFile(b.eventLogPath("api"))
	if !strings.Contains(string(log), "is gone without stopping the service") {
		t.Errorf("spm.log of api = %q", log)
	}
	if _, gone := b.supervisorGone("api"); gone {
		t.Error("the dead supervisor is still recorded")
	}
	if log, _ := os.ReadFile(b.eventLogPath("idle")); len(log) > 0 {
		t.Errorf("a disabled service was recovered: %q", log)
	}
	if missing := b.missingSupervisors(); len(missing) != 0 {
		t.Errorf("missingSupervisors() = %v", missing)
	}
}

// The recovery task is registered while an enabled user service exists and
// removed once none is left.
func TestWindowsRefreshUserRecovery(t *testing.T) {
	original := windowsExecCommand
	windowsUserRecoveryTask = true
	t.Cleanup(func() { windowsExecCommand, windowsUserRecoveryTask = original, false })
	var calls []string
	windowsExecCommand = func(name string, args ...string) *exec.Cmd {
		calls = append(calls, name+" "+strings.Join(args, " "))
		// Nothing is registered yet: /Query fails.
		if len(args) > 0 && args[0] == "/Query" {
			return exec.Command("cmd.exe", "/d", "/c", "exit /b 1")
		}
		return exec.Command("cmd.exe", "/d", "/c", "exit /b 0")
	}
	b := &windowsBackend{root: localTempDir(t), stdout: io.Discard, stderr: io.Discard}
	writeUserService(t, b, "api", true, 0)
	if err := b.refreshUserRecovery(""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(calls, "\n"), "/Create /TN "+b.recoveryTaskName()) {
		t.Fatalf("recovery task not registered: %v", calls)
	}
	launcher, err := os.ReadFile(b.recoveryLauncherPath())
	if err != nil || !strings.Contains(string(launcher), "__windows-recover") {
		t.Fatalf("launcher = %q, %v", launcher, err)
	}
	calls = nil
	if err := b.refreshUserRecovery("api"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(calls, "\n"), "/Create") {
		t.Fatalf("recovery task registered without an enabled service: %v", calls)
	}
	if _, err := os.Stat(b.recoveryLauncherPath()); !os.IsNotExist(err) {
		t.Fatalf("launcher left behind: %v", err)
	}
}

func TestWindowsRecoveryTaskRunsEveryMinute(t *testing.T) {
	xml := renderWindowsRecoveryTask(`C:\spm\recovery.vbs`, "S-1-5-21-1", "InteractiveToken")
	for _, want := range []string{"<Interval>PT1M</Interval>", "IgnoreNew", "InteractiveToken", "recovery.vbs"} {
		if !strings.Contains(xml, want) {
			t.Errorf("recovery task XML lacks %q:\n%s", want, xml)
		}
	}
}

// A killed supervisor is an abnormal end of the service: it is started again
// for always and the on-failure policies, not for on-success or no, as
// launchd's KeepAlive does on macOS.
func TestWindowsRecoveryFollowsTheRestartPolicy(t *testing.T) {
	t.Setenv("SPM_RUNTIME_DIR", localTempDir(t))
	b := &windowsBackend{root: localTempDir(t), stdout: io.Discard, stderr: io.Discard}
	want := map[string]bool{"always": true, "on-failure": true, "on-abnormal": true, "on-success": false, "no": false}
	for policy := range want {
		writeUserService(t, b, policy, true, deadPID(t))
		config, err := b.readConfig(policy)
		if err != nil {
			t.Fatal(err)
		}
		config.Restart = policy
		if err := b.writeConfig(config); err != nil {
			t.Fatal(err)
		}
	}
	missing := strings.Join(b.missingSupervisors(), ",")
	_ = b.recoverUserServices()
	for policy, recovered := range want {
		if strings.Contains(","+missing+",", ","+policy+",") != recovered {
			t.Errorf("--restart %s: reported missing = %v, want %v (%s)", policy, !recovered, recovered, missing)
		}
		log, _ := os.ReadFile(b.eventLogPath(policy))
		if strings.Contains(string(log), "starting it again") != recovered {
			t.Errorf("--restart %s: recovered = %v, want %v", policy, !recovered, recovered)
		}
	}
}
