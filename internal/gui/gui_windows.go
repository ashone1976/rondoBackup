//go:build windows

package gui

import (
	"bytes"
	"image/png"
	"path/filepath"
	"sync"
	"time"

	"github.com/tailscale/walk"

	"rondobackup/internal/app"
	"rondobackup/internal/platform"
	"rondobackup/internal/tray"
)

// Options collega la finestra al resto del programma.
type Options struct {
	// WebTab apre il pannello web su una pagina (per le schermate non ancora native).
	WebTab func(tab string)
	// ShowWindow apre la finestra all'avvio.
	ShowWindow bool
	// AskVaultCode chiede il codice dell'unità cifrata all'avvio.
	AskVaultCode bool
	// OnExit viene chiamata dopo la chiusura del ciclo dei messaggi.
	OnExit func()
}

type ui struct {
	a    *app.App
	opt  Options
	wapp *walk.Application
	mw   *walk.MainWindow
	ni   *walk.NotifyIcon

	icons    map[app.Status]*walk.Icon
	appIcon  *walk.Icon
	logo     *walk.Bitmap
	logoIcon *walk.Icon
	vaultDlg *walk.Dialog
	// showAfterDlg: aprire la finestra principale appena si chiude quella del codice.
	showAfterDlg bool
	// pageInit e pageRefresh: caricamento iniziale e aggiornamento della
	// pagina aperta (nil se la pagina non ne ha bisogno).
	pageInit, pageRefresh func()
	bold                  *walk.Font
	title                 *walk.Font
	quitting              bool
	trayHintShown         bool
	shownOnce             bool
	lastSt                app.Status

	ov       overview
	th       *theme
	nav      *navBar
	tabs     *walk.TabWidget
	pageCom  *walk.Composite
	sections []*section
	curSec   *section
	curPage  *walk.ScrollView

	trayRunAll, trayCancel, trayUnlock, trayLock, trayStatus *walk.Action
	vaultDlgOpen                                             bool
}

var (
	cur   *ui
	curMu sync.Mutex
)

// Run avvia l'interfaccia (bloccante, va chiamata dalla goroutine principale).
func Run(a *app.App, opt Options) {
	wapp, err := walk.InitApp()
	if err != nil {
		platform.MessageBox(platform.AppName, "Interfaccia non avviata: "+err.Error())
		return
	}
	u := &ui{a: a, opt: opt, wapp: wapp, icons: map[app.Status]*walk.Icon{}, lastSt: -1}
	u.loadIcons()
	loadBrandFonts()
	u.logo, u.logoIcon = logoBitmap()
	u.th = themeByID(a.Store.Get().UIStyle)
	u.bold, _ = walk.NewFont("Segoe UI", 9, walk.FontBold)
	u.title, _ = walk.NewFont("Segoe UI", 12, walk.FontBold)

	if err := u.buildWindow(); err != nil {
		platform.MessageBox(platform.AppName, "Finestra non creata: "+err.Error())
		return
	}
	if err := u.buildTray(); err != nil {
		a.Logger.Printf("icona nella tray: %v", err)
	}
	curMu.Lock()
	cur = u
	curMu.Unlock()

	a.OnChange = func(app.Status, string) { wapp.Synchronize(u.refresh) }
	u.refresh()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for range t.C {
			wapp.Synchronize(func() {
				if u.mw.Visible() {
					u.refresh()
				}
			})
		}
	}()

	if opt.ShowWindow {
		u.showWindow()
	}
	if opt.AskVaultCode {
		wapp.Synchronize(u.askVaultCode)
	}
	wapp.Run()
	if u.ni != nil {
		_ = u.ni.Dispose()
	}
	if opt.OnExit != nil {
		opt.OnExit()
	}
}

// Quit chiude l'interfaccia e fa terminare Run. Si può chiamare da qualsiasi goroutine.
func Quit() {
	curMu.Lock()
	u := cur
	curMu.Unlock()
	if u == nil {
		return
	}
	u.wapp.Synchronize(func() {
		u.quitting = true
		if u.ni != nil {
			_ = u.ni.SetVisible(false)
		}
		u.mw.Dispose()
		u.wapp.Exit(0)
	})
}

// Show porta in primo piano la finestra (es. clic su un'altra copia dell'app).
func Show() {
	curMu.Lock()
	u := cur
	curMu.Unlock()
	if u != nil {
		u.wapp.Synchronize(u.showWindow)
	}
}

func (u *ui) loadIcons() {
	load := func(name string) *walk.Icon {
		img, err := png.Decode(bytes.NewReader(tray.IconPNGNamed(name)))
		if err != nil {
			return nil
		}
		ic, err := walk.NewIconFromImage(img)
		if err != nil {
			return nil
		}
		return ic
	}
	u.icons[app.StatusIdle] = load("ok")
	u.icons[app.StatusRunning] = load("run")
	u.icons[app.StatusError] = load("error")
	u.icons[app.StatusSetup] = load("setup")
	u.appIcon = u.icons[app.StatusRunning]
}

func (u *ui) buildTray() error {
	ni, err := walk.NewNotifyIcon()
	if err != nil {
		return err
	}
	u.ni = ni
	_ = ni.SetIcon(u.icons[app.StatusSetup])
	_ = ni.SetToolTip(platform.AppName)
	ni.MouseDown().Attach(func(x, y int, button walk.MouseButton) {
		if button == walk.LeftButton {
			u.showWindow()
		}
	})

	menu := ni.ContextMenu().Actions()
	add := func(text string, fn func()) *walk.Action {
		act := walk.NewAction()
		_ = act.SetText(text)
		if fn != nil {
			act.Triggered().Attach(fn)
		}
		_ = menu.Add(act)
		return act
	}
	open := add("Apri RondoBackup", u.showWindow)
	_ = open.SetDefault(true)
	u.trayStatus = add("…", nil)
	_ = u.trayStatus.SetEnabled(false)
	_ = menu.Add(walk.NewSeparatorAction())
	u.trayRunAll = add("Esegui tutti i backup ora", u.runAll)
	u.trayCancel = add("Interrompi operazione in corso", u.a.Cancel)
	_ = menu.Add(walk.NewSeparatorAction())
	u.trayUnlock = add("Sblocca unità cifrata…", u.askVaultCode)
	u.trayLock = add("Blocca unità cifrata", func() { go u.a.VaultLock() })
	_ = menu.Add(walk.NewSeparatorAction())
	add("Apri cartella registro", func() { _ = platform.OpenFolder(filepath.Dir(u.a.LogPath())) })
	add("Esci", u.confirmQuit)
	return ni.SetVisible(true)
}

func (u *ui) confirmQuit() {
	if u.a.VaultStatus().Mounted {
		if walk.MsgBox(u.mw, platform.AppName, "Chiudendo RondoBackup l'unità cifrata viene bloccata dopo aver caricato le ultime modifiche, e i backup pianificati non verranno eseguiti.\n\nVuoi uscire?", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
			return
		}
	}
	u.a.Cancel()
	_ = u.ni.SetToolTip(platform.AppName + " – chiusura in corso…")
	go func() {
		_ = u.a.VaultLock()
		Quit()
	}()
}

func (u *ui) runAll() {
	if err := u.a.Ready(); err != nil {
		u.errorBox(err)
		return
	}
	go func() {
		for _, j := range u.a.Store.Get().Jobs {
			if j.Enabled {
				if err := u.a.RunJob(j.ID); err != nil {
					u.a.Logger.Printf("esecuzione di tutti i lavori %q: %v", j.Name, err)
				}
			}
		}
	}()
}

func (u *ui) errorBox(err error) {
	walk.MsgBox(u.mw, platform.AppName, err.Error(), walk.MsgBoxOK|walk.MsgBoxIconError)
}

// refresh aggiorna tray e finestra con lo stato corrente (thread dell'interfaccia).
func (u *ui) refresh() {
	st, msg := u.a.OverallStatus()
	if u.ni != nil {
		if st != u.lastSt {
			if ic := u.icons[st]; ic != nil {
				_ = u.ni.SetIcon(ic)
				_ = u.mw.SetIcon(ic)
			}
			u.lastSt = st
		}
		tip := platform.AppName + " – " + msg
		if len([]rune(tip)) > 120 {
			tip = string([]rune(tip)[:120])
		}
		_ = u.ni.SetToolTip(tip)
		_ = u.trayStatus.SetText(msg)
		_ = u.trayCancel.SetEnabled(st == app.StatusRunning)
		vs := u.a.VaultStatus()
		_ = u.trayUnlock.SetVisible(vs.Configured && !vs.Mounted && vs.Busy == "")
		_ = u.trayLock.SetVisible(vs.Configured && (vs.Mounted || vs.Busy != ""))
	}
	u.refreshOverview(st, msg)
	if u.pageRefresh != nil {
		u.pageRefresh()
	}
}
