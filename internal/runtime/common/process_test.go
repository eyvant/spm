package common

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestHoldsLockRejectsAReusedProcessID(t *testing.T) {
	if !HoldsLock(os.Getpid(), time.Now()) {
		t.Error("the process that wrote the lock does not hold it")
	}
	if HoldsLock(99999999, time.Now()) {
		t.Error("a process that does not exist holds the lock")
	}
	if runtime.GOOS == "linux" {
		return // start times are not checked there
	}
	if HoldsLock(os.Getpid(), time.Now().Add(-24*time.Hour)) {
		t.Error("a process that started after the lock was written holds it")
	}
}
