//go:build windows

package gui

import (
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/platform"
)

// askVaultCode chiede il codice e sblocca l'unità cifrata. Con un codice errato
// l'app continua a funzionare, ma l'unità resta chiusa.
func (u *ui) askVaultCode() {
	vs := u.a.VaultStatus()
	if !vs.Configured || vs.Mounted || vs.Busy != "" || u.vaultDlgOpen {
		return
	}
	u.vaultDlgOpen = true
	defer func() { u.vaultDlgOpen = false }()

	var (
		dlg      *walk.Dialog
		code     *walk.LineEdit
		msg      *walk.Label
		okBtn    *walk.PushButton
		cancel   *walk.PushButton
		unlocked bool
	)
	drive := platform.VaultMountPoint(vs.Drive)

	setMsg := func(text string, isErr bool) {
		_ = msg.SetText(text)
		if isErr {
			msg.SetTextColor(walk.RGB(0xC0, 0x20, 0x20))
		} else {
			msg.SetTextColor(walk.RGB(0x40, 0x40, 0x40))
		}
	}
	lockedFor := func() time.Duration {
		st := u.a.VaultStatus()
		if d := time.Until(st.LockedUntil); d > 0 {
			return d
		}
		return 0
	}

	try := func() {
		if d := lockedFor(); d > 0 {
			setMsg("Troppi codici errati: riprova tra "+Duration(d)+".", true)
			return
		}
		c := code.Text()
		if c == "" {
			setMsg("Inserisci il codice.", true)
			return
		}
		okBtn.SetEnabled(false)
		code.SetEnabled(false)
		setMsg("Verifica del codice…", false)
		go func() {
			err := u.a.VaultUnlock(c)
			u.wapp.Synchronize(func() {
				if err == nil {
					unlocked = true
					dlg.Accept()
					return
				}
				okBtn.SetEnabled(true)
				code.SetEnabled(true)
				_ = code.SetText("")
				code.SetFocus()
				setMsg(err.Error(), true)
				u.refresh()
			})
		}()
	}

	err := Dialog{
		AssignTo:      &dlg,
		Title:         platform.AppName + " – Unità cifrata",
		Icon:          u.appIcon,
		DefaultButton: &okBtn,
		CancelButton:  &cancel,
		MinSize:       Size{Width: 380, Height: 0},
		Layout:        VBox{Margins: Margins{Left: 14, Top: 14, Right: 14, Bottom: 14}, Spacing: 8},
		Children: []Widget{
			Label{Text: "Sblocca l'unità cifrata " + drive, Font: Font{Family: "Segoe UI", PointSize: 11, Bold: true}},
			Label{Text: "Inserisci il codice di sblocco. Senza codice RondoBackup continua a fare i backup, ma l'unità resta chiusa."},
			LineEdit{AssignTo: &code, PasswordMode: true},
			Label{AssignTo: &msg, Text: " ", MinSize: Size{Height: 34}},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				HSpacer{},
				PushButton{AssignTo: &okBtn, Text: "Sblocca", OnClicked: try},
				PushButton{AssignTo: &cancel, Text: "Non ora", OnClicked: func() { dlg.Cancel() }},
			}},
		},
	}.Create(u.dialogOwner())
	if err != nil {
		u.a.Logger.Printf("finestra del codice: %v", err)
		return
	}
	if u.dialogOwner() == nil {
		dlg.Starting().Attach(func() { centerOnScreen(dlg) })
	}
	code.SetFocus()
	dlg.Run()
	_ = unlocked
	u.refresh()
}
