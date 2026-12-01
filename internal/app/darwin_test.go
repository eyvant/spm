//go:build darwin

package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDarwinRuntimes points runtimeExecutable at empty runtime binaries.
func fakeDarwinRuntimes(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, name := range []string{supervisorRuntime, schedulerRuntime} {
		if err := os.WriteFile(filepath.Join(directory, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SPM_RUNTIME_DIR", directory)
	return directory
}

func TestDarwinApplyImportedStoppedPM2Service(t *testing.T) {
	fakeDarwinRuntimes(t)
	var output bytes.Buffer
	b := &darwinBackend{root: t.TempDir(), plistDir: t.TempDir(), uid: os.Getuid(), stdout: &output, stderr: io.Discard}
	if err := b.apply([]string{writeStoppedPM2Declaration(t)}); err != nil {
		t.Fatal(err)
	}
	config, err := b.readConfig("worker")
	if err != nil || config.Enabled || config.MaxMemory != "524288000" || !strings.Contains(output.String(), "installed (stopped)") {
		t.Fatalf("config = %#v, output = %q, err = %v", config, output.String(), err)
	}
	if _, err := os.Stat(b.servicePlistPath("worker")); err != nil {
		t.Fatalf("manual-start plist missing: %v", err)
	}
	if _, err := os.Stat(b.plistPath("worker")); !os.IsNotExist(err) {
		t.Fatalf("autostart plist stat error = %v, want not exist", err)
	}
}

func TestDarwinApplyWritesNativeResourceLimits(t *testing.T) {
	fakeDarwinRuntimes(t)
	b := &darwinBackend{root: t.TempDir(), plistDir: t.TempDir(), uid: os.Getuid(), stdout: io.Discard, stderr: io.Discard}
	path := filepath.Join(t.TempDir(), "spm.toml")
	data := `[[services]]
name = "worker"
command = ["/bin/echo", "ready"]
enable = false
[services.macos.properties.soft_resource_limits]
NumberOfFiles = 1024
[services.macos.properties.hard_resource_limits]
NumberOfFiles = 4096
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.apply([]string{path}); err != nil {
		t.Fatal(err)
	}
	plist, err := os.ReadFile(b.servicePlistPath("worker"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>SoftResourceLimits</key>\n  <dict>\n    <key>NumberOfFiles</key>\n    <integer>1024</integer>",
		"<key>HardResourceLimits</key>\n  <dict>\n    <key>NumberOfFiles</key>\n    <integer>4096</integer>",
	} {
		if !strings.Contains(string(plist), want) {
			t.Fatalf("plist missing %q:\n%s", want, plist)
		}
	}
}

func TestDarwinWritePlist(t *testing.T) {
	runtimes := fakeDarwinRuntimes(t)
	directory := t.TempDir()
	b := &darwinBackend{root: directory, plistDir: directory, uid: os.Getuid()}
	config := darwinServiceConfig{
		Version: darwinConfigVersion, Name: "api", Description: "API & worker",
		Cwd: directory, Command: []string{"/bin/echo", "<ready>"}, Env: []string{"MODE=a&b"},
		Restart: "on-failure", RestartSec: "4s", Enabled: true,
	}
	if err := b.writePlist(config); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "services", "api", "service.plist"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, expected := range []string{
		"<string>com.eyvant.spm.api</string>", "<string>" + filepath.Join(runtimes, supervisorRuntime) + "</string>",
		"<string>launchd</string>", "<string>" + directory + "</string>\n    <string>api</string>",
		"<string>API &amp; worker</string>", "<key>SuccessfulExit</key>", "<false/>",
		"<integer>4</integer>", "<key>MODE</key>", "<string>a&amp;b</string>",
		"<key>StandardOutPath</key>\n  <string>/dev/null</string>",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("plist does not contain %q:\n%s", expected, text)
		}
	}
	// The command itself lives in config.json, which the supervisor reads.
	if strings.Contains(text, "&lt;ready&gt;") || strings.Contains(text, "service.log") {
		t.Fatalf("plist should run the supervisor, not the command or a log redirect:\n%s", text)
	}
}

func TestDarwinXMLAndRestartPolicies(t *testing.T) {
	if got := darwinXMLEscape(`a<&>"'`); got != "a&lt;&amp;&gt;&quot;&apos;" {
		t.Fatalf("escape = %q", got)
	}
	fakeDarwinRuntimes(t)
	directory := t.TempDir()
	b := &darwinBackend{root: directory, plistDir: directory, uid: os.Getuid()}
	for policy, expected := range map[string]string{"always": "<true/>", "on-success": "<key>SuccessfulExit</key>", "no": ""} {
		config := darwinServiceConfig{Version: 1, Name: "job-" + strings.ReplaceAll(policy, "-", ""), Cwd: directory, Command: []string{"/usr/bin/true"}, Restart: policy, RestartSec: "500ms"}
		if err := b.writePlist(config); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(b.servicePlistPath(config.Name))
		if err != nil {
			t.Fatal(err)
		}
		if expected != "" && !strings.Contains(string(data), expected) {
			t.Fatalf("%s plist missing %q", policy, expected)
		}
		if policy == "no" && strings.Contains(string(data), "<key>KeepAlive</key>") {
			t.Fatalf("no policy unexpectedly has KeepAlive: %s", data)
		}
		if policy == "no" && !strings.Contains(string(data), "<key>ThrottleInterval</key>\n  <integer>1</integer>") {
			t.Fatalf("no policy should use a one-second launchd throttle: %s", data)
		}
	}
}

func TestDarwinThrottleRoundsRestartDelayUp(t *testing.T) {
	fakeDarwinRuntimes(t)
	directory := t.TempDir()
	b := &darwinBackend{root: directory, plistDir: directory, uid: os.Getuid()}
	config := darwinServiceConfig{Version: 1, Name: "worker", Cwd: directory, Command: []string{"/usr/bin/true"}, Restart: "always", RestartSec: "1500ms"}
	if err := b.writePlist(config); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(b.servicePlistPath(config.Name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<key>ThrottleInterval</key>\n  <integer>2</integer>") {
		t.Fatalf("restart delay should round up to whole seconds: %s", data)
	}
}

func TestRenderDarwinSchedulePlistUsesPortableRunner(t *testing.T) {
	config := darwinServiceConfig{Name: "backup", Description: "Nightly & safe", Enabled: true, Schedule: "*/5 * * * *"}
	plist := renderDarwinSchedulePlist(config, "com.eyvant.spm.backup", "/usr/local/bin/spm", "/tmp/schedule.json", "/tmp/state", "/tmp/service.log", "/tmp/spm.log", "timer", false)
	for _, want := range []string{"<key>StartInterval</key>", "<integer>60</integer>", "<string>run</string>", "Nightly &amp; safe", "<string>timer</string>", "<string>--events</string>\n    <string>/tmp/spm.log</string>", "<key>StandardOutPath</key>\n  <string>/dev/null</string>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("schedule plist does not contain %q:\n%s", want, plist)
		}
	}
}

func TestRenderDarwinDaemonExecutorHasNoPollingInterval(t *testing.T) {
	config := darwinServiceConfig{Name: "backup", Enabled: true, Schedule: "30 0 4 * * *"}
	plist := renderDarwinSchedulePlist(config, "com.eyvant.spm.backup", "/usr/local/bin/spm", "/tmp/schedule.json", "/tmp/state", "/tmp/service.log", "/tmp/spm.log", "daemon", false)
	if !strings.Contains(plist, "<string>run</string>") || !strings.Contains(plist, "<string>daemon</string>") {
		t.Fatalf("unexpected daemon executor plist:\n%s", plist)
	}
	if strings.Contains(plist, "<key>StartInterval</key>") || strings.Contains(plist, "<key>RunAtLoad</key>") {
		t.Fatalf("daemon executor unexpectedly has a native polling trigger:\n%s", plist)
	}
}

func TestRenderDarwinScheduleDaemon(t *testing.T) {
	plist := renderDarwinScheduleDaemonPlist("com.eyvant.spm.scheduler", "/usr/local/bin/spm", "/tmp/spm", "gui/501", "")
	for _, want := range []string{"<string>daemon</string>", "<key>RunAtLoad</key>", "<key>KeepAlive</key>", "<string>gui/501</string>", "<key>StandardOutPath</key>\n  <string>/dev/null</string>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("scheduler plist does not contain %q:\n%s", want, plist)
		}
	}
}

func TestDarwinScheduledDeclarationIsPortable(t *testing.T) {
	b := &darwinBackend{root: t.TempDir(), plistDir: t.TempDir(), uid: os.Getuid()}
	service := serviceDeclaration{Name: "job", Command: []string{"/usr/bin/true"}, Schedule: "*/5 9-17 1 * 1-5", Timezone: "Asia/Singapore", Persistent: true}
	config, err := b.prepareDeclaration(service)
	if err != nil {
		t.Fatal(err)
	}
	if config.Mode != "schedule" || config.Schedule != service.Schedule || config.Timezone != service.Timezone || !config.Persistent {
		t.Fatalf("unexpected schedule config: %#v", config)
	}
}

func TestDarwinLocalManagementAndReporting(t *testing.T) {
	fakeDarwinRuntimes(t)
	root := t.TempDir()
	plists := filepath.Join(root, "plists")
	var output bytes.Buffer
	b := &darwinBackend{root: root, plistDir: plists, uid: os.Getuid(), stdout: &output, stderr: io.Discard}
	regular := darwinServiceConfig{Version: darwinConfigVersion, Name: "api", Cwd: root, Command: []string{"/usr/bin/true"}, Restart: "no", RestartSec: "1s", Enabled: true}
	scheduled := darwinServiceConfig{Version: darwinConfigVersion, Name: "backup", Cwd: root, Command: []string{"/usr/bin/true"}, Restart: "no", RestartSec: "1s", Enabled: true, Mode: "schedule", Schedule: "0 * * * *"}
	for _, config := range []darwinServiceConfig{scheduled, regular} {
		if err := b.writeConfig(config); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := b.names(); err != nil || strings.Join(names, ",") != "api,backup" {
		t.Fatalf("names = %v, %v", names, err)
	}
	if err := b.list(listOptions{json: true}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name": "api"`, `"name": "backup"`, `"schedule": "0 * * * *"`} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("list output does not contain %q: %s", want, output.String())
		}
	}
	output.Reset()
	if err := b.status("backup"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "waiting") || !strings.Contains(output.String(), "0 * * * *") {
		t.Fatalf("schedule status: %s", output.String())
	}
	output.Reset()
	if err := b.status("api"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "launchd") || !strings.Contains(output.String(), "/usr/bin/true") {
		t.Fatalf("service status: %s", output.String())
	}
	if err := os.WriteFile(b.logPath("api"), []byte("first\nmatch this\nlast\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := b.logs([]string{"--lines", "2", "--grep", "match", "api"}); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "match this") || strings.Contains(got, "last") {
		t.Fatalf("filtered logs: %q", got)
	}
	if err := os.WriteFile(b.eventLogPath("api"), []byte("[2026-01-01T00:00:00Z] starting /usr/bin/true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.schedulerLogPath(), []byte("[2026-01-01T00:00:00Z] scheduler 7 started\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := b.logs([]string{"--spm", "api"}); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "starting /usr/bin/true") || strings.Contains(got, "match this") {
		t.Fatalf("spm logs: %q", got)
	}
	output.Reset()
	if err := b.logs([]string{"--scheduler"}); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "scheduler 7 started") {
		t.Fatalf("scheduler logs: %q", got)
	}
	for _, args := range [][]string{{"list", "--json"}, {"status", "api"}, {"logs", "--lines", "1", "api"}, {"doctor"}} {
		if err := b.run(args); err != nil {
			t.Errorf("run(%v): %v", args, err)
		}
	}
	for _, args := range [][]string{{"status"}, {"native"}, {"unknown"}} {
		if err := b.run(args); err == nil {
			t.Errorf("run(%v) unexpectedly succeeded", args)
		}
	}
	for _, selectors := range [][]string{nil, {"all", "api"}, {"bad/name"}} {
		if _, err := resolveServiceNames(selectors, b.names); err == nil {
			t.Errorf("resolveServiceNames(%v) unexpectedly succeeded", selectors)
		}
	}
	if err := b.removeMany([]string{"all"}); err == nil {
		t.Fatal("remove all without confirmation unexpectedly succeeded")
	}
	output.Reset()
	if err := b.removeMany([]string{"api"}); err != nil {
		t.Fatal(err)
	}
	if b.exists("api") || !strings.Contains(output.String(), "api deleted") {
		t.Fatalf("regular service was not deleted: %s", output.String())
	}
}

func TestDarwinEnvironmentAndRejectedOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.env")
	if err := os.WriteFile(path, []byte("# comment\nA=from-file\nQUOTED='hello world'\nINVALID\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := darwinEnvironment(darwinServiceConfig{EnvFile: path, Env: []string{"A=override", "B=value", "INVALID"}})
	if env["A"] != "override" || env["B"] != "value" || env["QUOTED"] != "hello world" {
		t.Fatalf("environment = %#v", env)
	}
	options := []startOptions{
		{startLimitBurst: "2"}, {cronRestart: "* * * * *"}, {maxMemory: "0"},
		{execStartPre: []string{"true"}}, {onFailure: []string{"notify"}},
		{health: healthConfig{Probe: probeConfig{Kind: "http"}}}, {serviceType: "forking"},
		{pidFile: "/tmp/pid"}, {timezone: "UTC"}, {instances: 2}, {sandbox: "strict"},
	}
	for _, option := range options {
		if err := rejectDarwinStartOptions(option); err == nil {
			t.Errorf("options %#v unexpectedly accepted", option)
		}
	}
	if err := rejectDarwinStartOptions(startOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinDeclarationPlans(t *testing.T) {
	root := t.TempDir()
	var output bytes.Buffer
	b := &darwinBackend{root: root, plistDir: filepath.Join(root, "plists"), uid: os.Getuid(), stdout: &output, stderr: io.Discard}
	services := []serviceDeclaration{{Name: "api", Command: []string{"/usr/bin/true"}}}
	if err := b.printDeclarationPlan(services, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "create\tapi") {
		t.Fatalf("create plan: %s", output.String())
	}
	desired, err := b.prepareDeclaration(services[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := b.writeConfig(desired); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := b.printDeclarationPlan(services, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "unchanged\tapi") {
		t.Fatalf("unchanged plan: %s", output.String())
	}
	services[0].Description = "changed"
	output.Reset()
	if err := b.printDeclarationPlan(services, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"update\tapi", "-  config =", "+  config ="} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("detailed update plan missing %q: %s", want, output.String())
		}
	}
}

// launchctl print gives the coalitions' states after the service's own.
func TestParseLaunchdStateSkipsNestedSections(t *testing.T) {
	const output = `gui/501/com.eyvant.spm.api = {
	active count = 1
	path = /Users/me/Library/LaunchAgents/com.eyvant.spm.api.plist
	state = %s

	program = /Users/me/.local/bin/spm-supervisor
	arguments = {
		/Users/me/.local/bin/spm-supervisor
		pid = 9
	}

	runs = 2
%s	last exit code = 1

	resource coalition = {
		ID = 488
		state = active
		active count = 1
	}

	jetsam coalition = {
		ID = 489
		state = active
	}

	job state = running
}
`
	for _, test := range []struct {
		state, pid string
		want       serviceState
	}{
		{"running", "\tpid = 123\n", serviceState{active: "active", sub: "running", pid: "123", restarts: "2", execStatus: "1"}},
		{"not running", "", serviceState{active: "inactive", sub: "not running", restarts: "2", execStatus: "1"}},
	} {
		if got := parseLaunchdState(fmt.Sprintf(output, test.state, test.pid)); got != test.want {
			t.Errorf("state %q = %+v, want %+v", test.state, got, test.want)
		}
	}
}

func TestDarwinNativeLifecycleWithCommandBoundary(t *testing.T) {
	original := darwinExecCommand
	darwinExecCommand = func(string, ...string) *exec.Cmd {
		return exec.Command("/bin/sh", "-c", "printf '\\tstate = running\\n\\tpid = 123\\n\\truns = 1\\n'")
	}
	t.Cleanup(func() { darwinExecCommand = original })
	root := t.TempDir()
	var output bytes.Buffer
	b := &darwinBackend{root: root, plistDir: filepath.Join(root, "plists"), uid: os.Getuid(), stdout: &output, stderr: io.Discard}
	if err := b.start([]string{"--name", "api", "--no-enable", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"restart", "stop", "enable", "disable"} {
		if err := b.controlMany(action, []string{"api"}); err != nil {
			t.Fatalf("%s service: %v", action, err)
		}
	}
	if err := b.native([]string{"launchd", "print", "api"}); err != nil {
		t.Fatal(err)
	}
	if err := b.schedule([]string{"--name", "job", "--interval", "5min", "--on-boot", "1min", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	config, err := b.readConfig("job")
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		if err := b.setScheduledEnabled(config, enabled); err != nil {
			t.Fatal(err)
		}
		config.Enabled = enabled
	}
	if err := b.removeMany([]string{"api", "job"}); err != nil {
		t.Fatal(err)
	}
	if b.exists("api") || b.exists("job") {
		t.Fatal("services survived removal")
	}
}

func TestDarwinUpgradeRuntimeRestartsSchedulerDaemon(t *testing.T) {
	original := darwinExecCommand
	var calls []string
	darwinExecCommand = func(name string, args ...string) *exec.Cmd {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return exec.Command("/usr/bin/true")
	}
	t.Cleanup(func() { darwinExecCommand = original })
	root := t.TempDir()
	var output bytes.Buffer
	b := &darwinBackend{root: root, plistDir: filepath.Join(root, "plists"), uid: os.Getuid(), stdout: &output, stderr: io.Discard}

	// Without scheduled jobs there is no daemon to restart.
	if err := b.upgradeRuntime(upgradeComponents{supervisor: true, scheduler: true}); err != nil || len(calls) != 0 || output.Len() != 0 {
		t.Fatalf("empty upgrade = %v, calls %q, output %q", err, calls, output.String())
	}
	if err := b.schedule([]string{"--name", "job", "--interval", "5min", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	calls, output = nil, bytes.Buffer{}
	if err := b.upgradeRuntime(upgradeComponents{supervisor: true, scheduler: true}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "bootout "+b.domain()+"/"+b.scheduleDaemonLabel()) || !strings.Contains(joined, "bootstrap "+b.domain()+" "+b.scheduleDaemonPlistPath()) {
		t.Fatalf("scheduler daemon was not restarted: %s", joined)
	}
	if !strings.Contains(output.String(), "spm scheduler restarted") {
		t.Fatalf("missing restart report: %q", output.String())
	}
}

// A namespace's launchd jobs carry their own label prefix and data directory,
// and its scheduler daemon starts the namespace's jobs.
func TestDarwinNamespaceNames(t *testing.T) {
	useNamespace(t, "eyvant")
	b, err := newDarwinBackend(io.Discard, io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(b.root) != "spm_eyvant" {
		t.Fatalf("namespace root = %q", b.root)
	}
	if b.label("host") != "com.eyvant.spm_eyvant.host" || b.scheduleDaemonLabel() != "com.eyvant.spm_eyvant.scheduler" {
		t.Fatalf("labels = %q %q", b.label("host"), b.scheduleDaemonLabel())
	}
	plist := renderDarwinScheduleDaemonPlist(b.scheduleDaemonLabel(), "/usr/local/bin/spm-scheduler", b.root, "gui/501", namespace)
	if !strings.Contains(plist, "<string>--namespace</string>\n    <string>eyvant</string>") {
		t.Fatalf("scheduler plist does not pass the namespace:\n%s", plist)
	}
	if plist := renderDarwinScheduleDaemonPlist("com.eyvant.spm.scheduler", "/usr/local/bin/spm-scheduler", "/tmp/spm", "gui/501", ""); strings.Contains(plist, "--namespace") {
		t.Fatalf("default scheduler plist passes a namespace:\n%s", plist)
	}
}
