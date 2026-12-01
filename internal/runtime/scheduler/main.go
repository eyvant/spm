package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/eyvant/spm/internal/runtime/common"
)

// Main is the spm-scheduler entry point:
//
//	spm-scheduler version
//	spm-scheduler daemon --root ROOT [--domain DOMAIN] [--namespace NAMESPACE]
//	spm-scheduler run --config FILE --state-dir DIR [--log FILE] [--events FILE] [--activation KIND] [--force]
func Main(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: spm-scheduler version | daemon --root ROOT [--domain DOMAIN] [--namespace NAMESPACE] | run --config FILE --state-dir DIR")
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, common.VersionLine("spm-scheduler"))
		return nil
	case "run":
		return Run(args[1:], stdout, stderr)
	case "daemon":
		options, err := parseDaemonArgs(args[1:])
		if err != nil {
			return err
		}
		root := options.root
		trigger, err := platformTrigger(options.domain, options.namespace)
		if err != nil {
			return err
		}
		log, closeLog := OpenDaemonLog(root, stderr)
		defer closeLog()
		fmt.Fprintf(log, "scheduler %d (build %s) started\n", os.Getpid(), common.BuildID())
		err = RunDaemon(context.Background(), root, trigger, log)
		if err != nil {
			fmt.Fprintf(log, "scheduler %d stopped: %v\n", os.Getpid(), err)
		}
		return err
	default:
		return fmt.Errorf("unknown spm-scheduler command %q", args[0])
	}
}

// daemonOptions are the scheduler daemon's options. The namespace names the
// jobs it starts (see common.ValidateNamespace); the default namespace's
// daemons, registered before namespaces existed, pass none.
type daemonOptions struct {
	root      string
	domain    string
	namespace string
}

func parseDaemonArgs(args []string) (daemonOptions, error) {
	var options daemonOptions
	for index := 0; index < len(args); index += 2 {
		if index+1 >= len(args) {
			return options, fmt.Errorf("%s requires a value", args[index])
		}
		switch args[index] {
		case "--root":
			options.root = args[index+1]
		case "--domain":
			options.domain = args[index+1]
		case "--namespace":
			options.namespace = args[index+1]
		default:
			return options, fmt.Errorf("unknown scheduler daemon option %q", args[index])
		}
	}
	if !filepath.IsAbs(options.root) {
		return options, errors.New("scheduler daemon requires an absolute --root")
	}
	if err := common.ValidateNamespace(options.namespace); err != nil {
		return options, err
	}
	options.root = filepath.Clean(options.root)
	return options, nil
}
