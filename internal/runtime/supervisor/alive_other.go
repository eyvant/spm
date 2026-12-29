//go:build !windows

package supervisor

import "github.com/eyvant/spm/internal/runtime/common"

func recordedSupervisorAlive(pid int) bool { return common.ProcessAlive(pid) }

func recordedServiceAlive(state State) bool { return common.ProcessAlive(state.PID) }
