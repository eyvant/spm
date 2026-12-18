//go:build windows

package supervisor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

// supervisorLockWait is how long a supervisor waits for another one of the
// same service to exit: during an upgrade handoff the detaching supervisor
// may still be finishing.
var supervisorLockWait uint32 = 15_000 // milliseconds

// SupervisorMutexName is the mutex a supervisor holds while it runs, so two
// supervisors never run one service. At logon the Startup folder and the
// recovery task may start one at the same time, and a killed supervisor's
// PID in state.json cannot tell the second one apart from a process that got
// that PID later.
func (l Layout) SupervisorMutexName(name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(l.Root))))
	namespace := `Local\`
	if l.Global {
		namespace = `Global\`
	}
	return namespace + "spm-supervisor-" + hex.EncodeToString(sum[:8]) + "-" + name
}

// acquireSupervisorLock takes the service's supervisor mutex and returns
// the function that releases it. A mutex belongs to the thread that took it,
// so one locked thread takes it, holds it, and releases it. Windows also
// releases it when the process exits or is killed; the next supervisor then
// gets it as abandoned.
func acquireSupervisorLock(l Layout, name string) (func(), error) {
	mutexName, err := windows.UTF16PtrFromString(l.SupervisorMutexName(name))
	if err != nil {
		return nil, err
	}
	result := make(chan error, 1)
	release := make(chan struct{})
	released := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(released)
		handle, err := windows.CreateMutex(nil, false, mutexName)
		if handle == 0 {
			result <- fmt.Errorf("create supervisor lock: %w", err)
			return
		}
		defer windows.CloseHandle(handle)
		event, err := windows.WaitForSingleObject(handle, supervisorLockWait)
		switch {
		case err != nil:
			result <- fmt.Errorf("take supervisor lock: %w", err)
		case event == windows.WAIT_OBJECT_0 || event == windows.WAIT_ABANDONED:
			// WAIT_ABANDONED: the previous supervisor was killed.
			result <- nil
			<-release
			_ = windows.ReleaseMutex(handle)
		default:
			result <- errors.New("another supervisor is running this service")
		}
	}()
	if err := <-result; err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() { close(release); <-released })
	}, nil
}
