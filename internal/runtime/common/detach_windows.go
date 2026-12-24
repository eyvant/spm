//go:build windows

package common

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// DetachedFlags are the creation flags of a process that must outlive the
// program that starts it: no console, and no share in its Ctrl+C.
const DetachedFlags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP

// StartOutsideJob starts the command build returns, with
// CREATE_BREAKAWAY_FROM_JOB added to its creation flags, so it leaves the
// job objects of the program that runs spm. Such a program (a desktop app, a
// terminal, an IDE, a CI runner) may terminate its job when it exits, and
// every process in it with it; a supervisor or a service must not go too.
//
// A job that does not allow breakaway makes CreateProcess fail with access
// denied. The command is then built and started again without the flag, and
// insideJob reports that it shares the caller's job. Nested jobs that only
// partly allow breakaway also end up there. build is called once per
// attempt, since an exec.Cmd cannot be started twice.
func StartOutsideJob(build func() *exec.Cmd) (cmd *exec.Cmd, insideJob bool, err error) {
	cmd = build()
	addCreationFlags(cmd, windows.CREATE_BREAKAWAY_FROM_JOB)
	err = cmd.Start()
	if err == nil || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return cmd, false, err
	}
	cmd = build()
	if err := cmd.Start(); err != nil {
		return cmd, false, err
	}
	return cmd, true, nil
}

func addCreationFlags(cmd *exec.Cmd, flags uint32) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= flags
}
