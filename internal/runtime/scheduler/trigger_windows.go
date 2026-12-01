//go:build windows

package scheduler

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"github.com/eyvant/spm/internal/runtime/common"
)

// platformTrigger starts a job's on-demand Task Scheduler task.
func platformTrigger(_, namespace string) (func(string) error, error) {
	prefix := common.NativePrefix(namespace)
	return func(name string) error {
		command := exec.Command("schtasks.exe", "/Run", "/TN", prefix+name+"-schedule")
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), err)
		}
		return nil
	}, nil
}
