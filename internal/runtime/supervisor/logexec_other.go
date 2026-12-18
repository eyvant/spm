//go:build !windows && !darwin && !linux

package supervisor

import (
	"errors"
	"io"
)

func logExec([]string, io.Writer) error {
	return errors.New("spm-supervisor systemd is supported only on Linux")
}

func logWriter([]string, io.Writer) error {
	return errors.New("spm-supervisor systemd is supported only on Linux")
}
