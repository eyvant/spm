//go:build darwin

package common

import (
	"time"

	"golang.org/x/sys/unix"
)

func processStarted(pid int) (time.Time, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(info.Proc.P_starttime.Unix()), true
}
