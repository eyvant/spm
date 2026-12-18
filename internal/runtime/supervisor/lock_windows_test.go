//go:build windows

package supervisor

import "testing"

// A second supervisor of the same service does not start while the first
// one runs; another service is not affected.
func TestSupervisorLockAllowsOneSupervisorPerService(t *testing.T) {
	original := supervisorLockWait
	supervisorLockWait = 200
	t.Cleanup(func() { supervisorLockWait = original })
	l := Layout{Root: t.TempDir()}
	release, err := acquireSupervisorLock(l, "api")
	if err != nil {
		t.Fatalf("first supervisor: %v", err)
	}
	if _, err := acquireSupervisorLock(l, "api"); err == nil {
		t.Fatal("a second supervisor of api took the lock")
	}
	releaseWorker, err := acquireSupervisorLock(l, "worker")
	if err != nil {
		t.Fatalf("another service: %v", err)
	}
	releaseWorker()
	// Once the first supervisor returns, the next one starts.
	release()
	next, err := acquireSupervisorLock(l, "api")
	if err != nil {
		t.Fatalf("supervisor after the first returned: %v", err)
	}
	next()
}
