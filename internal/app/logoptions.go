package app

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/eyvant/spm/internal/runtime/common"
)

const (
	logModeFile    = "file"
	logModeJournal = "journal"
	// minLogMaxBytes keeps --log-max-size from rotating on every line.
	minLogMaxBytes = 4096
)

// savedLogMode is the log mode of a saved service. Services saved before
// --log existed wrote to the journal and keep doing so until they are
// changed with --log.
func savedLogMode(mode string) string {
	if mode == "" {
		return logModeJournal
	}
	return mode
}

// persistedLogMode is how a log mode is saved: the journal, which every
// service used before --log existed, is saved as no value, so that the
// config of a service that keeps it stays byte for byte the same across an
// upgrade, and spm apply does not report it as changed.
func persistedLogMode(mode string) string {
	if mode == logModeJournal {
		return ""
	}
	return mode
}

// validateLog checks --log, --log-max-size and --log-backups. The size and
// backup count apply only to files: journald keeps what its own settings
// allow, for all services together.
func (o *startOptions) validateLog() error {
	switch o.logMode {
	case logModeFile:
	case logModeJournal:
		if o.logMaxSize != "" || o.logBackups != "" {
			return errors.New("--log-max-size and --log-backups apply to --log file; with --log journal, journald's SystemMaxUse in journald.conf limits the journal of all services together")
		}
	default:
		return fmt.Errorf("invalid --log %q: use file or journal", o.logMode)
	}
	_, _, err := o.logLimits()
	return err
}

// logLimits returns the rotation size and backup count, defaults included.
func (o startOptions) logLimits() (int64, int, error) {
	maxBytes, backups := common.DefaultLogMaxBytes, common.DefaultLogBackups
	if o.logMaxSize != "" {
		size, err := common.ParseLogSize(o.logMaxSize)
		if err != nil || size < minLogMaxBytes {
			return 0, 0, fmt.Errorf("invalid --log-max-size %q: use a size of at least 4K, such as 512K, 10M or 1G", o.logMaxSize)
		}
		maxBytes = size
	}
	if o.logBackups != "" {
		count, err := strconv.Atoi(o.logBackups)
		if err != nil || count < 0 || count > common.MaxLogBackups {
			return 0, 0, fmt.Errorf("invalid --log-backups %q: use a number from 0 to %d", o.logBackups, common.MaxLogBackups)
		}
		backups = count
	}
	return maxBytes, backups, nil
}

// requireFileLog rejects --log journal where spm itself keeps the logs.
func (o startOptions) requireFileLog(platform string) error {
	if o.logMode == logModeJournal {
		return fmt.Errorf("--log journal needs systemd's journald; on %s spm keeps every service's output in rotating files (--log file)", platform)
	}
	return nil
}

// supervisorLog is the rotation spm-supervisor and spm-scheduler apply on
// Windows and macOS, as saved in the service's config; unset values keep
// the defaults. Call it after the options have been validated.
func (o startOptions) supervisorLog() (int64, *int) {
	maxBytes, backups, err := o.logLimits()
	if err != nil || o.logMaxSize == "" && o.logBackups == "" {
		return 0, nil
	}
	return maxBytes, &backups
}
