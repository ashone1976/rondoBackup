//go:build windows

package engine

import (
	"os/exec"
	"syscall"
)

// hideWindow avvia il processo con una console nascosta: anche ssh, avviato da
// restic, eredita la console invisibile e non compaiono finestre.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// interrupt termina restic. Un'app senza console non può inviare CTRL+BREAK a
// un'altra console, quindi il processo viene terminato; gli eventuali lock
// rimasti sul repository vengono rimossi con "unlock" prima dell'esecuzione
// successiva.
func interrupt(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
