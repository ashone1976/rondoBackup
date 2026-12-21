//go:build !windows

package platform

import (
	"os"
	"os/exec"
	"runtime"
)

// OpenURL apre un indirizzo nel browser predefinito.
func OpenURL(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}

// OpenFolder apre una cartella nel file manager.
func OpenFolder(path string) error { return OpenURL(path) }

// SetAutostart non è ancora implementato fuori da Windows.
func SetAutostart(enable bool) error { return nil }

// IsElevated indica se il processo è eseguito come root.
func IsElevated() bool { return os.Geteuid() == 0 }

// SingleInstance non è ancora implementato fuori da Windows.
func SingleInstance() (func(), bool) { return func() {}, true }

// RestrictFile imposta i permessi 0600.
func RestrictFile(path string) error { return os.Chmod(path, 0o600) }

// MessageBox scrive il messaggio sullo standard error.
func MessageBox(title, text string) { println(title + ": " + text) }

// SetAdminTask non è disponibile fuori da Windows.
func SetAdminTask(enable bool) error { return nil }

// RelaunchElevated non è disponibile fuori da Windows.
func RelaunchElevated() error { return nil }

// RegisterNotifications non fa nulla fuori da Windows.
func RegisterNotifications(iconPath string) error { return nil }

// Notify non fa nulla fuori da Windows.
func Notify(title, body string) error { return nil }

// OnShutdown non è necessario fuori da Windows (si usano i segnali).
func OnShutdown(reason string, fn func()) {}

// ListenQuit non è implementato fuori da Windows (si usano i segnali).
func ListenQuit(fn func()) {}

// SignalQuit non è implementato fuori da Windows.
func SignalQuit() bool { return false }

// SetInstalledVersion non fa nulla fuori da Windows.
func SetInstalledVersion(v string) {}
