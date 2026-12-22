//go:build !windows

package vault

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

func hideWindow(cmd *exec.Cmd) {}

// isMounted confronta il dispositivo della cartella con quello della cartella padre.
func isMounted(point string) bool {
	var a, b syscall.Stat_t
	if syscall.Stat(point, &a) != nil || syscall.Stat(filepath.Dir(point), &b) != nil {
		return false
	}
	return a.Dev != b.Dev
}

func bindToParent(cmd *exec.Cmd) {}

// KillStray serve solo su Windows.
func KillStray(bin string) int { return 0 }
