//go:build !windows

package engine

import (
	"os"
	"os/exec"
)

func hideWindow(cmd *exec.Cmd) {}

func interrupt(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(os.Interrupt)
}
