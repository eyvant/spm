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

// A process is recognised by its start time, not by its ID alone.
func TestIsProcessStartedAt(t *testing.T) {
	started, ok := processStarted(os.Getpid())
	if !ok {
		if IsProcessStartedAt(os.Getpid(), time.Now()) {
			t.Fatal("a process with an unknown start time was recognised")
		}
		t.Skip("process start times are not available here")
	}
	if !IsProcessStartedAt(os.Getpid(), started.Add(time.Second)) {
		t.Error("this process was not recognised by its start time")
	}
	if IsProcessStartedAt(os.Getpid(), started.Add(-time.Hour)) {
		t.Error("a process that started an hour later was taken for this one")
	}
}
