package app

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readTestUnit(t *testing.T, a *application, name string) string {
	t.Helper()
	data, err := os.ReadFile(a.unitPath(name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A new Linux service keeps its output in rotating files: the command runs
// behind spm-supervisor systemd, and Restart= also applies when the log
// writer died and SIGPIPE ended the command.
func TestStartDefaultsToLogFiles(t *testing.T) {
	a, _ := newTestApplication(t, &fakeRunner{})
	if err := a.start([]string{"--name", "api", "--cwd", a.unitDir, "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	unit := readTestUnit(t, a, "api")
	directory, _ := linuxLogDir("api", false)
	logFile := filepath.Join(directory, "service.log")
	for _, want := range []string{
		` "systemd" "--log" ` + quoteSystemdExec(logFile) + ` "--max-bytes" "10485760" "--backups" "5" "--" `,
		"Restart=always\nRestartSec=3s\n" + logRestartForce,
		"ReadWritePaths=-" + escapeSystemdPath(directory) + "\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	if info, err := os.Stat(directory); err != nil || !info.IsDir() {
		t.Errorf("log directory was not created: %v", err)
	}
	if config, err := a.readServiceConfig("api"); err != nil || config.Log != logModeFile {
		t.Errorf("saved log mode = %q, %v", config.Log, err)
	}
}

func TestStartLogOptions(t *testing.T) {
	a, _ := newTestApplication(t, &fakeRunner{})
	if err := a.start([]string{"--name", "api", "--cwd", a.unitDir, "--restart", "no", "--log-max-size", "512K", "--log-backups", "2", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	unit := readTestUnit(t, a, "api")
	if !strings.Contains(unit, `"--max-bytes" "524288" "--backups" "2" "--"`) {
		t.Errorf("unit does not use the requested limits:\n%s", unit)
	}
	if strings.Contains(unit, logRestartForce) {
		t.Errorf("Restart=no service is restarted after SIGPIPE:\n%s", unit)
	}
	if err := a.start([]string{"--name", "plain", "--cwd", a.unitDir, "--log", "journal", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	if unit := readTestUnit(t, a, "plain"); strings.Contains(unit, `"systemd" "--log"`) || strings.Contains(unit, logRestartForce) {
		t.Errorf("--log journal unit runs the log writer:\n%s", unit)
	}
	for _, args := range [][]string{
		{"--log", "syslog"},
		{"--log", "journal", "--log-max-size", "10M"},
		{"--log", "journal", "--log-backups", "3"},
		{"--log-max-size", "1K"},
		{"--log-max-size", "ten"},
		{"--log-backups", "-1"},
		{"--log-backups", "1001"},
	} {
		args = append([]string{"--name", "bad", "--cwd", a.unitDir}, append(args, "go", "--", "version")...)
		if err := a.start(args); err == nil {
			t.Errorf("start %v succeeded", args)
		}
	}
}

// systemd creates a system service's log directory for its User=.
func TestSystemServiceLogDirectory(t *testing.T) {
	options := defaultStartOptions()
	options.name, options.cwd, options.command = "api", "/srv/api", []string{"/usr/bin/api"}
	a := &application{system: true}
	unit, err := a.renderServiceUnit(options)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unit, "LogsDirectory=spm/api\n") || strings.Contains(unit, "ReadWritePaths=") {
		t.Errorf("system unit:\n%s", unit)
	}
}

// Each instance of a template service writes its own file.
func TestInstancesWriteOneLogFileEach(t *testing.T) {
	a, _ := newTestApplication(t, &fakeRunner{})
	startInstances(t, a, "2")
	template, err := os.ReadFile(a.templatePath("api"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(template), "service-%i.log") {
		t.Errorf("template does not log per instance:\n%s", template)
	}
	files, journal, err := a.linuxLogFiles([]string{"api"})
	if err != nil || len(journal) != 0 || len(files) != 2 || files[0].label != "api@0" || !strings.HasSuffix(files[1].path, "service-1.log") {
		t.Errorf("linuxLogFiles = %+v, %v, %v", files, journal, err)
	}
}

// Services saved before --log existed keep the journal, also when they are
// started again with --force.
func TestSavedServicesWithoutLogModeKeepTheJournal(t *testing.T) {
	a, _ := newTestApplication(t, &fakeRunner{})
	if err := a.start([]string{"--name", "api", "--cwd", a.unitDir, "--log", "journal", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	config, err := a.readServiceConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	config.Log = ""
	if err := a.writeServiceConfig("api", config); err != nil {
		t.Fatal(err)
	}
	if err := a.start([]string{"--name", "api", "--force", "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	if unit := readTestUnit(t, a, "api"); strings.Contains(unit, `"systemd" "--log"`) {
		t.Errorf("an old service moved to log files:\n%s", unit)
	}
	if options := optionsFromPersisted("api", persistedStartConfig{}, false); options.logMode != logModeJournal {
		t.Errorf("saved config without log = %q", options.logMode)
	}
	var output strings.Builder
	writeDeclaration(&output, "api", persistedStartConfig{Command: []string{"/bin/api"}})
	if !strings.Contains(output.String(), `log = "journal"`) {
		t.Errorf("export of an old service:\n%s", output.String())
	}
}

// spm set all --log file moves every journal service to log files and
// leaves a service that already writes them alone.
func TestSetAllMovesServicesToLogFiles(t *testing.T) {
	runner := &fakeRunner{}
	a, output := newTestApplication(t, runner)
	for _, name := range []string{"old", "older"} {
		if err := a.start([]string{"--name", name, "--cwd", a.unitDir, "--log", "journal", "go", "--", "version"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.start([]string{"--name", "new", "--cwd", a.unitDir, "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	newUnit := readTestUnit(t, a, "new")
	runner.calls = nil
	output.Reset()
	// old is stopped, older runs.
	runner.runFunc = func(name string, args ...string) ([]byte, error) {
		if name == "systemctl" && slices.Contains(args, "is-active") {
			if slices.Contains(args, "spm-old.service") {
				return []byte("inactive\n"), nil
			}
			return []byte("active\n"), nil
		}
		return nil, nil
	}
	if err := a.mutateConfig("set", []string{"all", "--log", "file"}); err != nil {
		t.Fatal(err)
	}
	calls := callsString(runner.calls)
	if strings.Contains(calls, "start spm-") || !strings.Contains(output.String(), "old updated (stopped)") || !strings.Contains(output.String(), "older updated; the change applies at the next restart") {
		t.Errorf("set all without --now started or restarted a service: %q %s", output.String(), calls)
	}
	for _, name := range []string{"old", "older"} {
		if unit := readTestUnit(t, a, name); !strings.Contains(unit, `"systemd" "--log"`) {
			t.Errorf("%s still writes to the journal:\n%s", name, unit)
		}
	}
	if !strings.Contains(newUnit, `"systemd" "--log"`) || readTestUnit(t, a, "new") != newUnit || !strings.Contains(output.String(), "new: unchanged") || strings.Contains(calls, "spm-new.service") {
		t.Errorf("a file service was touched: %q %s", output.String(), calls)
	}
	// --now restarts what runs, and still leaves old stopped.
	runner.calls = nil
	if err := a.mutateConfig("set", []string{"all", "--now", "--env", "MODE=1"}); err != nil {
		t.Fatal(err)
	}
	calls = callsString(runner.calls)
	if strings.Contains(calls, "start spm-old.service") || !strings.Contains(calls, "restart spm-older.service") || !strings.Contains(calls, "restart spm-new.service") {
		t.Errorf("set all --now: %s", calls)
	}
	runner.runFunc = nil
	if err := a.mutateConfig("set", []string{"all", "--log", "journal"}); err != nil {
		t.Fatal(err)
	}
	if config, err := a.readServiceConfig("old"); err != nil || config.Log != "" {
		t.Errorf("--log journal saved %q: %v", config.Log, err)
	}
	if err := a.mutateConfig("set", []string{"all", "--command", "--", "go", "env"}); err == nil {
		t.Error("set all accepted --command")
	}
}

// spm logs reads a --log file service's files, and the journal for the
// rest; --spm still reads systemd's records.
func TestLogsReadsLogFiles(t *testing.T) {
	runner := &fakeRunner{}
	a, output := newTestApplication(t, runner)
	if err := a.start([]string{"--name", "api", "--cwd", a.unitDir, "go", "--", "version"}); err != nil {
		t.Fatal(err)
	}
	directory, _ := linuxLogDir("api", false)
	if err := os.WriteFile(filepath.Join(directory, "service.log.1"), []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "service.log"), []byte("first\nsecond match\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner.calls = nil
	output.Reset()
	if err := a.logs([]string{"api", "--lines", "2"}); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != "first\nsecond match\n" || len(runner.calls) != 0 {
		t.Errorf("logs printed %q and ran %s", got, callsString(runner.calls))
	}
	if err := a.logs([]string{"api", "--output", "cat"}); err == nil {
		t.Error("--output was accepted for a --log file service")
	}
	if err := a.logs([]string{"api", "--spm"}); err != nil || !strings.Contains(callsString(runner.calls), "USER_UNIT=spm-api.service") {
		t.Errorf("--spm did not read the journal: %v %s", err, callsString(runner.calls))
	}
	if err := a.remove("api"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Errorf("delete left the log files: %v", err)
	}
}

func TestDeclarationResetsLogOptions(t *testing.T) {
	args := strings.Join(serviceDeclaration{Name: "api", Command: []string{"api"}, LogBackups: "3"}.startArgs(true, false), " ")
	if !strings.Contains(args, "--log file --log-max-size  --log-backups ") || !strings.HasSuffix(strings.SplitN(args, "--log-backups 3", 2)[0], " ") {
		t.Errorf("start arguments = %s", args)
	}
}

// Upgrading spm changes nothing for a declared service created before --log
// existed: such a service saved no log mode and writes to the journal, and
// applying the same declaration, without a log key, leaves it alone. A new
// service in the file gets the default, and log = "file" moves the old one.
func TestApplyAfterUpgradeKeepsTheJournal(t *testing.T) {
	directory := localTempDir(t)
	path := filepath.Join(directory, "spm.toml")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var output strings.Builder
	a := &application{runner: &fakeRunner{}, stdout: &output, stderr: io.Discard, unitDir: directory, configDir: filepath.Join(directory, "config")}
	old := "[[services]]\nname = \"api\"\ncommand = [\"go\", \"version\"]\n"
	// What spm wrote before --log: the journal, and no log in the config.
	write(old + "log = \"journal\"\n")
	if err := a.apply([]string{path}); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(a.serviceConfigPath("api"))
	if err != nil || strings.Contains(string(config), `"log"`) {
		t.Fatalf("a journal service saved a log mode: %v\n%s", err, config)
	}
	write(old + "\n[[services]]\nname = \"web\"\ncommand = [\"go\", \"env\"]\n")
	output.Reset()
	if err := a.inspectDeclaration("diff", []string{path}); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "unchanged\tapi") || !strings.Contains(got, "create\tweb") {
		t.Fatalf("diff after upgrade = %q", got)
	}
	if err := a.apply([]string{path}); err != nil {
		t.Fatal(err)
	}
	if unit := readTestUnit(t, a, "web"); !strings.Contains(unit, `"systemd" "--log"`) {
		t.Errorf("a new declared service does not log to files:\n%s", unit)
	}
	write(old + "log = \"file\"\n")
	output.Reset()
	if err := a.inspectDeclaration("diff", []string{path}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "update\tapi") {
		t.Fatalf("log = \"file\" does not move the service: %q", output.String())
	}
}
