//go:build windows

package supervisor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/eyvant/spm/internal/runtime/common"
)

// A supervisor detaching inside a test starts its output holder from the
// test binary (os.Executable), so the test binary must act as one.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--spm-test-handoff-child" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == "--spm-test-starts-services" {
		_, _ = io.ReadAll(os.Stdin) // until the test has put this process in its job
		executable, _ := os.Executable()
		child := func() *exec.Cmd { return exec.Command(executable, "--spm-test-handoff-child") }
		belongs := child()
		if err := belongs.Start(); err != nil {
			os.Exit(1)
		}
		left, _, err := common.StartOutsideJob(child)
		if err != nil {
			os.Exit(1)
		}
		fmt.Println(belongs.Process.Pid, left.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "hold-output" {
		if err := Main(os.Args[1:], os.Stdout, os.Stderr); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
