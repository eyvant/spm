//go:build !windows && !darwin

package supervisor

import (
	"errors"
	"fmt"
	"io"

	"github.com/eyvant/spm/internal/runtime/common"
)

// Main is the spm-supervisor entry point on Linux:
//
//	spm-supervisor version
//	spm-supervisor systemd --log PATH [--max-bytes N] [--backups N] -- COMMAND [ARG...]
//
// systemd supervises services on this platform; spm-supervisor only keeps a
// service's output in rotating log files (see logExec). log-writer is the
// helper process that systemd starts for that.
func Main(args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Fprintln(stdout, common.VersionLine("spm-supervisor"))
		return nil
	}
	if len(args) > 0 {
		switch args[0] {
		case "systemd":
			return logExec(args[1:], stderr)
		case "log-writer":
			return logWriter(args[1:], stderr)
		}
	}
	return errors.New("spm-supervisor supervises services only on Windows and macOS; on this platform systemd does, and spm-supervisor systemd only keeps a service's output in rotating log files")
}
