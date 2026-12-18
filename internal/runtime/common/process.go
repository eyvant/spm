package common

import "time"

// lockClockSlack absorbs the difference between file and process timestamps.
const lockClockSlack = 2 * time.Second

// HoldsLock reports whether the process that wrote its ID to a lock file at
// the given time is still running. A killed process leaves its ID behind and
// the system may give that ID to another one, so a process that started after
// the lock was written is not its owner.
func HoldsLock(pid int, written time.Time) bool {
	if !ProcessAlive(pid) {
		return false
	}
	started, ok := processStarted(pid)
	return !ok || !started.After(written.Add(lockClockSlack))
}

// IsProcessStartedAt reports whether pid is alive and is the process that
// started at the given time: a dead process's ID may have been given to
// another one. When the start time cannot be read it reports false, so a
// caller never acts on a process it cannot identify.
func IsProcessStartedAt(pid int, at time.Time) bool {
	if pid <= 0 || at.IsZero() || !ProcessAlive(pid) {
		return false
	}
	started, ok := processStarted(pid)
	if !ok {
		return false
	}
	difference := started.Sub(at)
	return difference <= lockClockSlack && difference >= -lockClockSlack
}
