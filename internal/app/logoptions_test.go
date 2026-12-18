package app

import "testing"

func TestSupervisorLogLimits(t *testing.T) {
	options := defaultStartOptions()
	if maxBytes, backups := options.supervisorLog(); maxBytes != 0 || backups != nil {
		t.Errorf("defaults are saved as %d, %v", maxBytes, backups)
	}
	options.logMaxSize, options.logBackups = "1M", "2"
	if maxBytes, backups := options.supervisorLog(); maxBytes != 1<<20 || backups == nil || *backups != 2 {
		t.Errorf("supervisorLog() = %d, %v", maxBytes, backups)
	}
	options.logBackups = "0"
	if _, backups := options.supervisorLog(); backups == nil || *backups != 0 {
		t.Errorf("--log-backups 0 is lost: %v", backups)
	}
	if err := options.requireFileLog("Windows"); err != nil {
		t.Error(err)
	}
	options.logMode = logModeJournal
	if err := options.requireFileLog("Windows"); err == nil {
		t.Error("--log journal was accepted on Windows")
	}
}
