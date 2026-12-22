//go:build windows

package gui

import (
	"bytes"
	"image/png"
	"path/filepath"
	"sync"
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"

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

	icons     map[app.Status]*walk.Icon
	appIcon   *walk.Icon
	bold      *walk.Font
	title     *walk.Font
	quitting  bool
	shownOnce bool
	lastSt    app.Status

	ov       overview
	nav      *walk.ToolBar
	pageCom  *walk.Composite
	sections []*section
	curSec   *section
	curPage  *walk.Composite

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

func (u *ui) showWindow() {
	u.refresh()
	if !u.shownOnce {
		u.shownOnce = true
		_ = u.mw.SetSize(walk.Size{Width: 960, Height: 680})
		centerOnScreen(u.mw)
	}
	u.mw.Show()
	if win.IsIconic(u.mw.Handle()) {
		win.ShowWindow(u.mw.Handle(), win.SW_RESTORE)
	}
	u.mw.BringToTop()
	_ = u.mw.Activate()
}

// section è una sezione della finestra, scelta dal menu a sinistra. La pagina
// viene creata quando la si apre e distrutta quando si passa a un'altra.
type section struct {
	title  string
	build  func() []Widget
	action *walk.Action
	// onClose azzera i riferimenti ai controlli della pagina distrutta.
	onClose func()
}

func (u *ui) buildWindow() error {
	u.sections = []*section{
		{title: "Panoramica", build: u.overviewWidgets, onClose: func() { u.ov = overview{} }},
		{title: "Lavori di backup", build: u.webWidgets("Lavori di backup", "jobs", "Crea e modifica i lavori: cartelle, esclusioni, pianificazione e conservazione delle versioni.")},
		{title: "Ripristino", build: u.webWidgets("Ripristino", "restore", "Scegli una versione, sfoglia i file e ripristinali in una cartella.")},
		{title: "Unità cifrata", build: u.webWidgets("Unità cifrata", "vault", "Crea, sblocca e gestisci l'unità cifrata sullo Storage Box.")},
		{title: "Destinazione", build: u.webWidgets("Destinazione", "storage", "Storage Box, chiave SSH e repository.")},
		{title: "Notifiche email", build: u.webWidgets("Notifiche email", "mail", "Server SMTP e indirizzi per gli avvisi.")},
		{title: "Impostazioni", build: u.webWidgets("Impostazioni", "settings", "Avvio automatico, manutenzione e aggiornamenti.")},
		{title: "Registro", build: u.webWidgets("Registro", "log", "Le ultime righe del registro.")},
	}
	err := MainWindow{
		AssignTo: &u.mw,
		Title:    platform.AppName,
		Icon:     u.appIcon,
		Size:     Size{Width: 960, Height: 680},
		MinSize:  Size{Width: 720, Height: 520},
		Layout:   HBox{MarginsZero: true, SpacingZero: true},
		Visible:  false,
		Children: []Widget{
			Composite{
				Layout: VBox{Margins: Margins{Left: 6, Top: 12, Right: 0, Bottom: 6}},
				Children: []Widget{
					ToolBar{
						AssignTo:    &u.nav,
						Orientation: Vertical,
						ButtonStyle: ToolBarButtonTextOnly,
					},
					VSpacer{},
				},
			},
			Composite{
				AssignTo: &u.pageCom,
				Layout:   HBox{MarginsZero: true, SpacingZero: true},
			},
		},
	}.Create()
	if err != nil {
		return err
	}
	acts := u.nav.Actions()
	for _, sec := range u.sections {
		sec := sec
		act := walk.NewAction()
		_ = act.SetCheckable(true)
		_ = act.SetExclusive(true)
		_ = act.SetText(sec.title)
		act.Triggered().Attach(func() { u.openSection(sec) })
		sec.action = act
		_ = acts.Add(act)
	}
	u.openSection(u.sections[0])

	// Chiudere la finestra la nasconde: l'app resta nella tray per i backup pianificati.
	u.mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		if !u.quitting {
			*canceled = true
			u.mw.Hide()
		}
	})
	return nil
}

func (u *ui) openSection(sec *section) {
	if u.curSec == sec && u.curPage != nil {
		_ = sec.action.SetChecked(true)
		return
	}
	u.pageCom.SetSuspended(true)
	defer u.pageCom.SetSuspended(false)
	if u.curPage != nil {
		if u.curSec != nil && u.curSec.onClose != nil {
			u.curSec.onClose()
		}
		u.curPage.SetVisible(false)
		_ = u.curPage.SetParent(nil)
		u.curPage.Dispose()
		u.curPage = nil
	}
	var page *walk.Composite
	err := Composite{
		AssignTo: &page,
		Layout:   VBox{Margins: Margins{Left: 18, Top: 14, Right: 18, Bottom: 14}, Spacing: 10},
		Children: sec.build(),
	}.Create(NewBuilder(u.pageCom))
	if err != nil {
		u.a.Logger.Printf("pagina %q: %v", sec.title, err)
		return
	}
	u.curPage, u.curSec = page, sec
	_ = sec.action.SetChecked(true)
	u.refresh()
}

// webWidgets è una pagina segnaposto che apre la stessa schermata nel pannello web.
func (u *ui) webWidgets(title, tab, desc string) func() []Widget {
	return func() []Widget {
		return []Widget{
			Label{Text: title, Font: Font{Family: "Segoe UI", PointSize: 12, Bold: true}},
			Label{Text: desc},
			Label{Text: "Questa schermata sarà presto disponibile qui. Nel frattempo puoi usare il pannello."},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				PushButton{Text: "Apri nel pannello…", OnClicked: func() {
					if u.opt.WebTab != nil {
						u.opt.WebTab(tab)
					}
				}},
				HSpacer{},
			}},
			VSpacer{},
		}
	}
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

// dialogOwner restituisce la finestra principale se visibile; altrimenti nil,
// così la finestra di dialogo compare al centro dello schermo e sulla barra delle applicazioni.
func (u *ui) dialogOwner() walk.Form {
	if u.mw != nil && u.mw.Visible() {
		return u.mw
	}
	return nil
}

// centerOnScreen mette una finestra al centro dell'area di lavoro principale.
func centerOnScreen(f walk.Form) {
	wa := walk.PrimaryMonitor().WorkArea() // in pixel
	b := f.BoundsPixels()
	_ = f.SetBoundsPixels(walk.Rectangle{X: wa.X + (wa.Width-b.Width)/2, Y: wa.Y + (wa.Height-b.Height)/3, Width: b.Width, Height: b.Height})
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
}
