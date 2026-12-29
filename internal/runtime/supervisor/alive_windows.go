//go:build windows

package supervisor

import (
	"strings"

	"github.com/eyvant/spm/internal/runtime/common"
)

// IsSupervisorName reports whether a program's file name is one that runs as
// a supervisor.
func IsSupervisorName(name string) bool {
	return strings.EqualFold(name, "spm-supervisor.exe") || strings.EqualFold(name, "spm.exe")
}

// recordedSupervisorAlive reports whether a recorded supervisor runs. One that
// was started elevated may not be opened by an ordinary process, and neither
// may a system process that got a dead supervisor's ID, so there the program's
// name decides.
func recordedSupervisorAlive(pid int) bool {
	return common.ProcessAlive(pid) && (common.CanOpenProcess(pid) || IsSupervisorName(common.ProcessName(pid)))
}

// recordedServiceAlive reports whether a recorded service process runs. One
// that may not be opened is the service only while its supervisor runs.
func recordedServiceAlive(state State) bool {
	return common.ProcessAlive(state.PID) && (state.SupervisorPID > 0 || common.CanOpenProcess(state.PID))
}
