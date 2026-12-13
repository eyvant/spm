//go:build !windows && !darwin

package common

import "time"

// processStarted is unknown here: systemd runs schedules on Linux, so no spm
// lock depends on it.
func processStarted(int) (time.Time, bool) { return time.Time{}, false }
