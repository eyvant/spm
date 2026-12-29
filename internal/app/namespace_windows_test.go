//go:build windows

package app

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A namespace's Windows services keep their own data directory and native
// names, apart from the default installation's.
func TestWindowsNamespaceNames(t *testing.T) {
	appData, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	if err != nil {
		t.Skipf("resolve RoamingAppData: %v", err)
	}
	t.Setenv("SPM_WINDOWS_DATA_DIR", "")
	t.Setenv("APPDATA", appData)
	defaultBackend, err := newWindowsBackend(io.Discard, io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	useNamespace(t, "eyvant")
	b, err := newWindowsBackend(io.Discard, io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(appData, "spm_eyvant"); !strings.EqualFold(b.root, want) {
		t.Fatalf("namespace root = %q, want %q", b.root, want)
	}
	if strings.EqualFold(b.root, defaultBackend.root) {
		t.Fatal("namespace shares the default data directory")
	}
	if got := b.scmName("host"); got != "spm_eyvant-host" {
		t.Fatalf("SCM name = %q", got)
	}
	if got := filepath.Base(b.startupPath("host")); got != "spm_eyvant-host.lnk" {
		t.Fatalf("logon shortcut = %q", got)
	}
	if b.scheduleTaskName("job", "timer") != "spm_eyvant-job-schedule" || b.scheduleTaskName("job", "boot") != "spm_eyvant-job-schedule-boot" {
		t.Fatalf("scheduled task names = %q %q", b.scheduleTaskName("job", "timer"), b.scheduleTaskName("job", "boot"))
	}
	// The namespace's own data directory is its default one, so its
	// scheduler names carry the prefix but no root suffix.
	if b.scheduleDaemonRootSuffix() != "" {
		t.Fatalf("namespace root suffix = %q, want empty", b.scheduleDaemonRootSuffix())
	}
	if !strings.HasPrefix(b.scheduleDaemonTaskName(), "spm_eyvant-user-scheduler") {
		t.Fatalf("scheduler task = %q", b.scheduleDaemonTaskName())
	}
	if got := filepath.Base(b.scheduleDaemonStartupPath()); got != "spm_eyvant-schedule-daemon.lnk" {
		t.Fatalf("scheduler shortcut = %q", got)
	}
	if got := b.recoveryTaskName(); !strings.HasPrefix(got, "spm_eyvant-user-recovery-") {
		t.Fatalf("recovery task = %q", got)
	}
	if got := strings.Join(b.recoveryArguments(), " "); got != "--namespace eyvant __windows-recover --root "+b.root {
		t.Fatalf("recovery runs %q", got)
	}
	if got := b.spmCommand("run", "host"); got != "spm --namespace eyvant run host" {
		t.Fatalf("suggested command = %q", got)
	}
}
