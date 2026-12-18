//go:build linux

package supervisor

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/eyvant/spm/internal/runtime/common"
	"golang.org/x/sys/unix"
)

// logExecOptions are the flags log-exec and log-writer share.
type logExecOptions struct {
	path     string
	maxBytes int64
	backups  int
}

func parseLogExecFlags(name string, args []string, stderr io.Writer) (logExecOptions, []string, error) {
	options := logExecOptions{}
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.path, "log", "", "log file path")
	flags.Int64Var(&options.maxBytes, "max-bytes", common.DefaultLogMaxBytes, "rotate the log at this size")
	flags.IntVar(&options.backups, "backups", common.DefaultLogBackups, "rotated files to keep")
	if err := flags.Parse(args); err != nil {
		return options, nil, err
	}
	if options.path == "" {
		return options, nil, errors.New("--log is required")
	}
	if options.maxBytes <= 0 || options.backups < 0 {
		return options, nil, errors.New("--max-bytes must be positive and --backups not negative")
	}
	return options, flags.Args(), nil
}

func (o logExecOptions) writerArgs() []string {
	return []string{"--log", o.path, "--max-bytes", strconv.FormatInt(o.maxBytes, 10), "--backups", strconv.Itoa(o.backups)}
}

// logExec runs a systemd service's command with its stdout and stderr in a
// rotating log file, without becoming a second supervisor: it starts a log
// writer that reads a pipe, points stdout and stderr at the pipe, and then
// replaces itself with the command. The command keeps the PID systemd
// started, so MainPID, sd_notify, $MAINPID, stop signals and the exit status
// stay the command's own.
//
// If the log writer dies anyway, the command's next write to the broken pipe
// ends it with SIGPIPE, which systemd counts as a clean exit: a unit that
// runs spm-supervisor systemd must set RestartForceExitStatus=SIGPIPE so
// that Restart= applies.
//
//	spm-supervisor systemd --log PATH [--max-bytes N] [--backups N] -- COMMAND [ARG...]
func logExec(args []string, stderr io.Writer) error {
	options, command, err := parseLogExecFlags("systemd", args, stderr)
	if err != nil {
		return err
	}
	if len(command) == 0 {
		return errors.New("spm-supervisor systemd needs a command after --")
	}
	path, err := exec.LookPath(command[0])
	if err != nil {
		return fmt.Errorf("find %s: %w", command[0], err)
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find spm-supervisor: %w", err)
	}
	// Both ends are close-on-exec: the command gets the write end only as
	// its stdout and stderr, and the writer gets the read end only as its
	// stdin, so the writer sees EOF once the command and every process that
	// inherited its output have exited.
	reader, writer, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create output pipe: %w", err)
	}
	// The writer detaches: log-writer --detach starts the real writer and
	// exits, so the writer is not a child of the command (a command that
	// waits for any child must not reap it) and the unit's subreaper adopts
	// it. Waiting here means the writer holds the read end before the
	// command can write.
	starter := exec.Command(self, append([]string{"log-writer", "--detach"}, options.writerArgs()...)...)
	starter.Stdin = reader
	starter.Stdout = nil
	starter.Stderr = stderr
	if err := starter.Run(); err != nil {
		return fmt.Errorf("start log writer: %w", err)
	}
	_ = reader.Close()
	// Keep a copy of the original stderr (the journal) for an exec failure.
	journal, _ := unix.Dup(2)
	for _, target := range []int{1, 2} {
		if err := unix.Dup3(int(writer.Fd()), target, 0); err != nil {
			return fmt.Errorf("redirect output: %w", err)
		}
	}
	_ = writer.Close()
	err = syscall.Exec(path, command, os.Environ())
	// Exec failed: the command never ran. Report it where it will be seen
	// and exit as a shell does for a command it could not run.
	message := fmt.Sprintf("spm-supervisor: run %s: %v\n", path, err)
	_, _ = os.Stderr.WriteString(message)
	if journal >= 0 {
		_, _ = unix.Write(journal, []byte(message))
	}
	return ExitStatus{Code: 127}
}

// logWriter copies stdin into a rotating log until EOF. With --detach it
// starts a copy of itself on the same stdin and returns at once.
//
// It ignores the termination signals systemd sends when the unit stops: it
// must keep reading until the command's last output is in the file, and it
// exits on its own at EOF. A write error does not stop it either: it keeps
// reading and discards, so a full disk never blocks the command on a full
// pipe.
func logWriter(args []string, stderr io.Writer) error {
	detach := false
	if len(args) > 0 && args[0] == "--detach" {
		detach, args = true, args[1:]
	}
	options, _, err := parseLogExecFlags("log-writer", args, stderr)
	if err != nil {
		return err
	}
	if detach {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		child := exec.Command(self, append([]string{"log-writer"}, options.writerArgs()...)...)
		child.Stdin = os.Stdin
		child.Stderr = stderr
		// Its own session, so a signal sent to the command's process group
		// does not reach it.
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return child.Start()
	}
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGPIPE)
	// A writer that dies takes the command with it (see logExec), so a bug
	// here must cost the log, not the service: keep draining the pipe.
	defer func() {
		if recovered := recover(); recovered != nil {
			fmt.Fprintf(stderr, "spm-supervisor: log writer failed: %v; further output is discarded\n", recovered)
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
	}()
	log, err := common.OpenRotatingLog(options.path, options.maxBytes, options.backups)
	if err != nil {
		fmt.Fprintf(stderr, "spm-supervisor: open %s: %v; output is discarded\n", options.path, err)
		_, _ = io.Copy(io.Discard, os.Stdin)
		return nil
	}
	defer log.Close()
	buffer := make([]byte, 64*1024)
	failed := false
	for {
		count, readErr := os.Stdin.Read(buffer)
		if count > 0 && !failed {
			if _, err := log.Write(buffer[:count]); err != nil {
				fmt.Fprintf(stderr, "spm-supervisor: write %s: %v; further output is discarded\n", options.path, err)
				failed = true
			}
		}
		if readErr != nil {
			return nil
		}
	}
}
