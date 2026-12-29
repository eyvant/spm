package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/eyvant/spm/internal/runtime/common"
)

// On Linux a service started with --log file runs as
//
//	spm-supervisor systemd --log FILE --max-bytes N --backups N -- COMMAND...
//
// which starts a log writer and then becomes COMMAND, so systemd still
// supervises the command itself. See internal/runtime/supervisor/logexec_linux.go.

// logRestartForce makes Restart= apply when the log writer died and the
// command was ended by SIGPIPE, which systemd counts as a clean exit.
const logRestartForce = "RestartForceExitStatus=SIGPIPE\n"

// linuxSupervisorPath finds spm-supervisor next to spm.
var linuxSupervisorPath = func() (string, error) { return runtimeExecutable(supervisorRuntime) }

// linuxLogRoot is defaultLinuxLogRoot outside tests.
var linuxLogRoot = defaultLinuxLogRoot

// defaultLinuxLogRoot is where Linux services keep their log files:
// /var/log/spm for system services, $XDG_STATE_HOME/spm/services (by default
// ~/.local/state/spm/services) for user services, with spm_NAMESPACE for spm
// in a namespace.
func defaultLinuxLogRoot(system bool) (string, error) {
	if system {
		return "/var/log/" + common.DataDirName(namespace), nil
	}
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		if !filepath.IsAbs(state) {
			return "", errors.New("XDG_STATE_HOME must be an absolute path")
		}
		return filepath.Join(state, common.DataDirName(namespace), "services"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", common.DataDirName(namespace), "services"), nil
}

// linuxLogDir is the directory of a Linux service's log files.
func linuxLogDir(name string, system bool) (string, error) {
	root, err := linuxLogRoot(system)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, name), nil
}

// linuxLogFileName is a service's log file in its log directory; instances
// of a template service write one file each.
func linuxLogFileName(instance string) string {
	if instance == "" {
		return common.ServiceLogName
	}
	return "service-" + instance + ".log"
}

// prepareUnitLog resolves what a Linux unit with --log file needs, and
// creates a user service's log directory: under --sandbox the service can
// write there only if it exists before the service starts.
func (a *application) prepareUnitLog(options *startOptions) error {
	if options.logMode != logModeFile {
		return nil
	}
	supervisor, err := linuxSupervisorPath()
	if err != nil {
		return fmt.Errorf("--log file needs spm-supervisor: %w", err)
	}
	directory, err := linuxLogDir(options.name, a.system)
	if err != nil {
		return err
	}
	if !a.system {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return fmt.Errorf("create log directory: %w", err)
		}
	}
	instance := ""
	if options.instances > 0 {
		instance = instancePlaceholder
	}
	options.supervisorPath, options.logFile = supervisor, filepath.Join(directory, linuxLogFileName(instance))
	return nil
}

// renderServiceUnit renders a Linux service unit, resolving its log first.
func (a *application) renderServiceUnit(options startOptions) (string, error) {
	if err := a.prepareUnitLog(&options); err != nil {
		return "", err
	}
	return renderUnit(options, a.system)
}

// logExecCommand is what a unit with --log file runs in front of its
// command.
func logExecCommand(options startOptions) ([]string, error) {
	if options.supervisorPath == "" || options.logFile == "" {
		return nil, errors.New("the log file of a --log file unit was not resolved")
	}
	maxBytes, backups, err := options.logLimits()
	if err != nil {
		return nil, err
	}
	return []string{options.supervisorPath, "systemd", "--log", options.logFile, "--max-bytes", strconv.FormatInt(maxBytes, 10), "--backups", strconv.Itoa(backups), "--"}, nil
}

// logUnitProperties are the unit settings --log file adds.
func logUnitProperties(options startOptions, system bool) string {
	var builder strings.Builder
	if options.restart != "no" {
		builder.WriteString(logRestartForce)
	}
	if system {
		// systemd creates /var/log/spm/NAME owned by the service's User=,
		// and keeps it writable under ProtectSystem=.
		builder.WriteString("LogsDirectory=" + common.DataDirName(namespace) + "/" + options.name + "\n")
	} else {
		// --sandbox makes the home directory read-only.
		builder.WriteString("ReadWritePaths=-" + escapeSystemdPath(filepath.Dir(options.logFile)) + "\n")
	}
	return builder.String()
}

// serviceLogMode is the saved --log of a Linux service.
func (a *application) serviceLogMode(name string) string {
	config, err := a.readServiceConfig(name)
	if err != nil {
		return logModeJournal
	}
	return savedLogMode(config.Log)
}

// linuxLogFiles splits services into the log files of those started with
// --log file and the names of those that write to the journal.
func (a *application) linuxLogFiles(names []string) ([]logFile, []string, error) {
	var files []logFile
	var journal []string
	for _, name := range names {
		if a.serviceLogMode(name) != logModeFile {
			journal = append(journal, name)
			continue
		}
		directory, err := linuxLogDir(name, a.system)
		if err != nil {
			return nil, nil, err
		}
		count := a.instanceCount(name)
		if count == 0 {
			files = append(files, logFile{label: name, path: filepath.Join(directory, linuxLogFileName(""))})
			continue
		}
		for instance := 0; instance < count; instance++ {
			label := name + "@" + strconv.Itoa(instance)
			files = append(files, logFile{label: label, path: filepath.Join(directory, linuxLogFileName(strconv.Itoa(instance)))})
		}
	}
	return files, journal, nil
}

// logDescription says where a Linux service's output goes, for describe.
func (a *application) logDescription(name string, config persistedStartConfig) string {
	if savedLogMode(config.Log) != logModeFile {
		return "journal"
	}
	options := startOptions{logMode: logModeFile, logMaxSize: config.LogMaxSize, logBackups: config.LogBackups}
	maxBytes, backups, err := options.logLimits()
	if err != nil {
		return "file (" + err.Error() + ")"
	}
	directory, err := linuxLogDir(name, a.system)
	if err != nil {
		return "file"
	}
	return fmt.Sprintf("%s (rotates at %s, keeps %d)", directory, formatBytes(strconv.FormatInt(maxBytes, 10)), backups)
}
