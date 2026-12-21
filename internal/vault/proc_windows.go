//go:build windows

package vault

import (
	"os"
	"os/exec"
	"syscall"
)

func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

func isMounted(point string) bool {
	_, err := os.Stat(point + `\`)
	return err == nil
}
