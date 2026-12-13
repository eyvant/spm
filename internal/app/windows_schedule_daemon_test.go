//go:build windows

package app

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/eyvant/spm/internal/runtime/scheduler"
)

// stubScheduleCommands records schtasks and shortcut commands instead of
// running them.
func stubScheduleCommands(t *testing.T) *[]string {
	t.Helper()
	originalCommand, originalGrace := windowsExecCommand, scheduleDaemonGrace
	t.Cleanup(func() { windowsExecCommand, scheduleDaemonGrace = originalCommand, originalGrace })
	var calls []string
	windowsExecCommand = func(name string, args ...string) *exec.Cmd {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return exec.Command("cmd.exe", "/d", "/c", "exit /b 0")
	}
	scheduleDaemonGrace = 0
	return &calls
}

func writeScheduledJob(t *testing.T, b *windowsBackend, enabled bool) {
	t.Helper()
	config := windowsServiceConfig{Version: windowsStateVersion, Name: "job", Command: []string{"job.exe"}, Cwd: b.root, Mode: "schedule", Enabled: enabled, Schedule: "0 4 * * *"}
	if err := b.writeConfig(config); err != nil {
		t.Fatal(err)
	}
	record := scheduler.Record{Version: scheduler.RecordVersion, Name: "job", Command: config.Command, Schedule: config.Schedule, CreatedAt: time.Now()}
	if err := scheduler.WriteRecord(b.scheduleRecordPath("job"), record); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsReportsAMissingScheduler(t *testing.T) {
	stubScheduleCommands(t)
	var output, warnings bytes.Buffer
	b := &windowsBackend{root: localTempDir(t), stdout: &output, stderr: &warnings}
	reported := func() bool {
		t.Helper()
		output.Reset()
		warnings.Reset()
		if err := b.list(listOptions{json: true}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output.String(), "scheduler is not running") {
			t.Fatal("the warning went to stdout")
		}
		listed := strings.Contains(warnings.String(), "scheduler is not running")
		// doctor may fail for other reasons here: the runtimes are not
		// installed next to the test binary.
		output.Reset()
		_ = b.doctor()
		if failed := strings.Contains(output.String(), "FAIL  scheduler process"); failed != listed {
			t.Fatalf("list reported %v, doctor:\n%s", listed, output.String())
		}
		return listed
	}

	if reported() {
		t.Fatal("reported a missing scheduler without scheduled jobs")
	}
	writeScheduledJob(t, b, false)
	if reported() {
		t.Fatal("reported a missing scheduler for a disabled job")
	}
	writeScheduledJob(t, b, true)
	if !reported() {
		t.Fatal("did not report a scheduler that never started")
	}
	daemon := startFakeSpmProcess(t, "spm-scheduler.exe")
	writeSchedulerLock(t, b, daemon.Process.Pid, time.Now())
	if reported() {
		t.Fatal("reported a running scheduler as missing")
	}
	writeSchedulerLock(t, b, daemon.Process.Pid, time.Now().Add(-time.Hour))
	if !reported() {
		t.Fatal("accepted a process that reuses the scheduler's ID")
	}
	writeSchedulerLock(t, b, daemon.Process.Pid, time.Now())
	if err := daemon.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = daemon.Process.Wait()
	if !reported() {
		t.Fatal("did not report a killed scheduler")
	}
}

func TestWindowsEnsureScheduleDaemonStartsOnlyAMissingScheduler(t *testing.T) {
	calls := stubScheduleCommands(t)
	b := &windowsBackend{root: localTempDir(t), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	writeScheduledJob(t, b, false)
	if err := b.ensureScheduleDaemon(); err != nil || len(*calls) != 0 {
		t.Fatalf("disabled job: %v, %v", err, *calls)
	}
	writeScheduledJob(t, b, true)
	if err := b.ensureScheduleDaemon(); err != nil {
		t.Fatal(err)
	}
	if want := "schtasks.exe /Run /TN " + b.scheduleDaemonTaskName(); len(*calls) != 1 || (*calls)[0] != want {
		t.Fatalf("missing scheduler: %v, want %q", *calls, want)
	}
	*calls = nil
	daemon := startFakeSpmProcess(t, "spm-scheduler.exe")
	writeSchedulerLock(t, b, daemon.Process.Pid, time.Now())
	if err := b.ensureScheduleDaemon(); err != nil || len(*calls) != 0 {
		t.Fatalf("running scheduler: %v, %v", err, *calls)
	}
}
