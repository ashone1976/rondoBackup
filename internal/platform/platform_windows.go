//go:build windows

package platform

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// OpenURL apre un indirizzo nel browser predefinito.
func OpenURL(url string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

// OpenFolder apre una cartella in Esplora risorse.
func OpenFolder(path string) error {
	return exec.Command("explorer", path).Start()
}

// SetAutostart abilita o disabilita l'avvio automatico all'accesso dell'utente.
func SetAutostart(enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enable {
		err := k.DeleteValue(AppName)
		if errors.Is(err, registry.ErrNotExist) || errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(AppName, `"`+exe+`" --background`)
}

// IsElevated indica se il processo è avviato come amministratore (necessario per VSS).
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// SingleInstance impedisce di avviare due copie dell'app per lo stesso utente.
func SingleInstance() (release func(), ok bool) {
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\`+AppName+`-single-instance`))
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return func() {}, !errors.Is(err, windows.ERROR_ALREADY_EXISTS)
	}
	return func() { windows.CloseHandle(h) }, true
}

// RestrictFile limita l'accesso a un file al solo utente corrente e a SYSTEM
// (rimuovendo i permessi ereditati), come richiesto da OpenSSH per le chiavi.
func RestrictFile(path string) error {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return err
	}
	sddl := "D:P(A;;FA;;;" + u.User.Sid.String() + ")(A;;FA;;;SY)"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION,
		u.User.Sid, nil, dacl, nil)
}

// MessageBox mostra un messaggio all'utente.
func MessageBox(title, text string) {
	windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(title), windows.MB_OK|windows.MB_ICONINFORMATION)
}

// SetAdminTask crea o rimuove l'attività pianificata che avvia RondoBackup
// come amministratore all'accesso dell'utente (necessario per VSS).
// Richiede che il processo corrente sia già elevato.
func SetAdminTask(enable bool) error {
	script := `Unregister-ScheduledTask -TaskName 'RondoBackup' -Confirm:$false -ErrorAction SilentlyContinue`
	if enable {
		if !IsElevated() {
			return errors.New("per attivare l'avvio come amministratore riavvia prima RondoBackup come amministratore")
		}
		script = `$ErrorActionPreference = 'Stop'
$u = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$a = New-ScheduledTaskAction -Execute $env:RB_EXE -Argument '--background'
$t = New-ScheduledTaskTrigger -AtLogOn -User $u
$p = New-ScheduledTaskPrincipal -UserId $u -LogonType Interactive -RunLevel Highest
$s = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName 'RondoBackup' -Action $a -Trigger $t -Principal $p -Settings $s -Force | Out-Null`
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), "RB_EXE="+exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New("attività pianificata: " + err.Error() + " " + string(out))
	}
	return nil
}

// RelaunchElevated riavvia RondoBackup chiedendo i privilegi di amministratore (UAC).
func RelaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("runas"), windows.StringToUTF16Ptr(exe),
		windows.StringToUTF16Ptr("--replace"), nil, windows.SW_SHOWNORMAL)
}

const aumid = "Rondo.RondoBackup"

// RegisterNotifications registra l'identità dell'app per le notifiche di
// Windows (necessario per un'app non pacchettizzata). iconPath è un PNG.
func RegisterNotifications(iconPath string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\AppUserModelId\`+aumid, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("DisplayName", AppName); err != nil {
		return err
	}
	return k.SetStringValue("IconUri", iconPath)
}

// Notify mostra una notifica di Windows. Titolo e testo passano tramite
// variabili d'ambiente e vengono codificati per l'XML dallo script.
func Notify(title, body string) error {
	script := `$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$t = [Security.SecurityElement]::Escape($env:RB_TITLE)
$b = [Security.SecurityElement]::Escape($env:RB_BODY)
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:RB_AUMID).Show([Windows.UI.Notifications.ToastNotification]::new($x))`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), "RB_TITLE="+title, "RB_BODY="+body, "RB_AUMID="+aumid)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

const quitEventName = `Local\RondoBackup-quit`

// ListenQuit chiama fn quando un'altra istanza esegue "RondoBackup.exe --quit".
func ListenQuit(fn func()) {
	h, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(quitEventName))
	if err != nil {
		return
	}
	go func() {
		if ev, _ := windows.WaitForSingleObject(h, windows.INFINITE); ev == windows.WAIT_OBJECT_0 {
			fn()
		}
	}()
}

// SignalQuit chiede alla copia in esecuzione di chiudersi in modo pulito.
func SignalQuit() bool {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(quitEventName))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h) == nil
}

// SetInstalledVersion aggiorna la versione mostrata in "App installate".
func SetInstalledVersion(v string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\RondoBackup`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.SetStringValue("DisplayVersion", strings.TrimPrefix(v, "v"))
}
