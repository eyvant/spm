//go:build windows

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/eyvant/spm/internal/runtime/common"
	"github.com/eyvant/spm/internal/runtime/supervisor"
)

// A user service's supervisor holds the service in a job that ends it when
// the supervisor exits, so a killed supervisor takes its service down. System
// services come back through SCM recovery actions; user services start only
// at logon, through the Startup folder. The recovery task closes that gap: it
// runs every minute while the user is logged on and starts again every
// enabled user service whose supervisor was killed.

// windowsUserRecoveryTask is false in tests, which must not register tasks
// in the real Task Scheduler.
var windowsUserRecoveryTask = true

// windowsUserRecovery is the recovery task's trigger. MultipleInstancesPolicy
// IgnoreNew keeps one run at a time.
const windowsUserRecovery = "<TimeTrigger><Repetition><Interval>PT1M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition><StartBoundary>2000-01-01T00:00:00</StartBoundary><Enabled>true</Enabled></TimeTrigger>"

func (b *windowsBackend) recoveryTaskName() string {
	current, err := user.Current()
	if err != nil {
		return nativePrefix() + "user-recovery" + b.scheduleDaemonRootSuffix()
	}
	return nativePrefix() + "user-recovery-" + strings.ReplaceAll(current.Uid, "-", "") + b.scheduleDaemonRootSuffix()
}

func (b *windowsBackend) recoveryLauncherPath() string {
	return filepath.Join(b.root, "recovery.vbs")
}

func renderWindowsRecoveryTask(launcherPath, principal, logonType string) string {
	logonTypeXML := ""
	if logonType != "" {
		logonTypeXML = "<LogonType>" + windowsXMLEscape(logonType) + "</LogonType>"
	}
	return `<?xml version="1.0" encoding="UTF-16"?>` + "\n" +
		`<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">` + "\n" +
		"  <RegistrationInfo><Description>SPM: start user services whose supervisor was killed</Description></RegistrationInfo>\n" +
		"  <Triggers>" + windowsUserRecovery + "</Triggers>\n" +
		"  <Principals><Principal id=\"Author\"><UserId>" + windowsXMLEscape(principal) + "</UserId>" + logonTypeXML + "<RunLevel>LeastPrivilege</RunLevel></Principal></Principals>\n" +
		"  <Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>true</StartWhenAvailable><Enabled>true</Enabled><ExecutionTimeLimit>PT5M</ExecutionTimeLimit></Settings>\n" +
		"  <Actions Context=\"Author\"><Exec><Command>wscript.exe</Command><Arguments>//B //Nologo " + windowsXMLEscape(windowsQuoteCommand(launcherPath)) + "</Arguments></Exec></Actions>\n" +
		"</Task>\n"
}

// recoveryArguments run a recovery in this process's namespace.
func (b *windowsBackend) recoveryArguments() []string {
	return append(namespaceArgs(), "__windows-recover", "--root", b.root)
}

// recoveryTaskExists reports whether the recovery task is registered.
func (b *windowsBackend) recoveryTaskExists() bool {
	query := windowsExecCommand("schtasks.exe", "/Query", "/TN", b.recoveryTaskName())
	query.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return query.Run() == nil
}

// enabledUserServices lists the enabled user services that a supervisor
// runs, leaving out except.
func (b *windowsBackend) enabledUserServices(except string) []string {
	names, err := b.names()
	if err != nil {
		return nil
	}
	var enabled []string
	for _, name := range names {
		if name == except {
			continue
		}
		if config, err := b.readConfig(name); err == nil && config.Enabled && config.Mode != "schedule" {
			enabled = append(enabled, name)
		}
	}
	return enabled
}

// refreshUserRecovery registers the recovery task while an enabled user
// service exists, and removes it once none is left. except is a service that
// is about to stop being one.
func (b *windowsBackend) refreshUserRecovery(except string) error {
	if b.system || !windowsUserRecoveryTask {
		return nil
	}
	name := b.recoveryTaskName()
	if len(b.enabledUserServices(except)) == 0 {
		_ = b.deleteScheduledTask(name)
		_ = os.Remove(b.recoveryLauncherPath())
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	if err := writeWindowsHiddenLauncher(b.recoveryLauncherPath(), executable, b.recoveryArguments()); err != nil {
		return err
	}
	if b.recoveryTaskExists() {
		return nil
	}
	principal, logonType, err := b.scheduledTaskPrincipal("")
	if err != nil {
		return err
	}
	return b.createScheduledTask(name, renderWindowsRecoveryTask(b.recoveryLauncherPath(), principal, logonType))
}

// supervisorGone reports whether the supervisor recorded for name was killed:
// state.json still names it, because a supervisor clears its PID whenever it
// exits on its own, but no spm supervisor runs under that PID any more. The
// returned PID is the recorded one.
func (b *windowsBackend) supervisorGone(name string) (int, bool) {
	var recorded windowsServiceState
	data, err := os.ReadFile(b.statePath(name))
	if err != nil || json.Unmarshal(data, &recorded) != nil || recorded.SupervisorPID <= 0 {
		return 0, false
	}
	return recorded.SupervisorPID, !windowsIsSupervisorProcess(recorded.SupervisorPID)
}

// windowsIsSupervisorProcess reports whether pid is a running spm
// supervisor. A killed supervisor's PID can be given to another process.
// Its program's name is known also without permission to open it, as when the
// supervisor was started elevated and the recovery task is not.
func windowsIsSupervisorProcess(pid int) bool {
	if !windowsProcessAlive(pid) {
		return false
	}
	return supervisor.IsSupervisorName(common.ProcessName(pid))
}

// restartsAfterKill reports whether a service's restart policy covers its
// supervisor being killed. To the service that is an abnormal end, as it is
// on macOS, where launchd's KeepAlive starts a killed supervisor again for
// always and the on-failure policies, but not for on-success or no.
func (b *windowsBackend) restartsAfterKill(name string) bool {
	config, err := b.readConfig(name)
	return err == nil && windowsShouldRestart(config.Restart, errSupervisorKilled, 1)
}

var errSupervisorKilled = errors.New("supervisor was killed")

// killedSupervisors lists the enabled user services whose supervisor was
// killed and whose restart policy asks for them to run again.
func (b *windowsBackend) killedSupervisors() []string {
	var killed []string
	for _, name := range b.enabledUserServices("") {
		if _, gone := b.supervisorGone(name); gone && b.restartsAfterKill(name) {
			killed = append(killed, name)
		}
	}
	return killed
}

// recoverUserServices starts again every enabled user service whose
// supervisor was killed, as its restart policy asks. It is what the
// recovery task runs.
func (b *windowsBackend) recoverUserServices() error {
	var failures []string
	for _, name := range b.killedSupervisors() {
		pid, _ := b.supervisorGone(name)
		events := common.OpenEventLog(b.eventLogPath(name), nil)
		events.Printf("supervisor %d is gone without stopping the service; starting it again", pid)
		// Forget the dead supervisor, so a process that got its PID is not
		// taken for it.
		state := b.readState(name)
		state.SupervisorPID, state.PID = 0, 0
		if state.Status == "running" || state.Status == "starting" {
			state.Status = "stopped"
		}
		_ = b.writeState(state)
		if err := b.startManaged(name); err != nil {
			events.Printf("cannot start the service again: %v", err)
			failures = append(failures, name)
		}
		events.Close()
	}
	if len(failures) > 0 {
		return fmt.Errorf("could not start again: %s", strings.Join(failures, ", "))
	}
	return nil
}

// missingSupervisors lists the enabled user services whose supervisor was
// killed and that the recovery task has yet to start again.
func (b *windowsBackend) missingSupervisors() []string {
	if b.system {
		return nil
	}
	return b.killedSupervisors()
}

func (b *windowsBackend) warnMissingSupervisors(names []string) {
	for _, name := range names {
		fmt.Fprintf(b.stderr, "warning: the supervisor of %s was killed, so it is not running. Windows starts it again within a minute; run 'spm restart %s' to start it now.\n", name, name)
	}
}
