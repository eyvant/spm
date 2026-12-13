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
