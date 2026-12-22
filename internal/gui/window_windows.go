//go:build windows

package gui

import (
	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
)

// section è una sezione della finestra. Con il menu a sinistra o in alto la
// pagina viene creata quando la si apre e distrutta quando si passa a un'altra;
// con le schede sono create tutte all'inizio.
type section struct {
	title string
	glyph rune
	build func() []Widget
	// onClose azzera i riferimenti ai controlli della pagina distrutta.
	onClose func()
}

func (u *ui) makeSections() {
	u.sections = []*section{
		{title: "Panoramica", glyph: glyphHome, build: u.overviewWidgets, onClose: func() { u.ov = overview{} }},
		{title: "Lavori di backup", glyph: glyphJobs, build: u.jobsWidgets},
		{title: "Ripristino", glyph: glyphRestore, build: u.restoreWidgets},
		{title: "Unità cifrata", glyph: glyphLock, build: u.vaultWidgets},
		{title: "Destinazione", glyph: glyphCloud, build: u.storageWidgets},
		{title: "Notifiche email", glyph: glyphMail, build: u.mailWidgets},
		{title: "Impostazioni", glyph: glyphSettings, build: u.settingsWidgets},
		{title: "Registro", glyph: glyphLog, build: u.logWidgets},
		{title: "Guida", glyph: glyphHelp, build: u.guideWidgets},
	}
}

func (u *ui) pageLayout() Layout {
	if u.th.ident {
		return VBox{Margins: Margins{Left: 32, Top: 24, Right: 32, Bottom: 12}, Spacing: 16}
	}
	if u.th.cards {
		return VBox{Margins: Margins{Left: 24, Top: 18, Right: 24, Bottom: 12}, Spacing: 12}
	}
	return VBox{Margins: Margins{Left: 12, Top: 10, Right: 12, Bottom: 8}, Spacing: 8}
}

func (u *ui) buildWindow() error {
	u.makeSections()
	u.curSec, u.curPage, u.tabs, u.pageCom = nil, nil, nil, nil
	u.ov = overview{}

	var bg Brush
	if u.th.cards {
		bg = SolidColorBrush{Color: u.th.bg}
	}

	var body []Widget
	switch u.th.nav {
	case "tabs":
		var pages []TabPage
		for _, sec := range u.sections {
			pages = append(pages, TabPage{Title: sec.title, Layout: u.pageLayout(), Children: sec.build()})
		}
		body = []Widget{Composite{
			StretchFactor: 100,
			Layout:        VBox{Margins: Margins{Left: 8, Top: 8, Right: 8, Bottom: 0}},
			Children:      []Widget{TabWidget{AssignTo: &u.tabs, Pages: pages}},
		}}
	case "top":
		u.nav = &navBar{th: u.th, items: u.sections, onSelect: func(i int) { u.openSection(u.sections[i]) }}
		body = []Widget{
			Composite{
				MinSize:  Size{Height: navTopH96},
				MaxSize:  Size{Width: 100000, Height: navTopH96},
				Layout:   HBox{MarginsZero: true, SpacingZero: true},
				Children: []Widget{u.navWidget(u.nav)},
			},
			Composite{AssignTo: &u.pageCom, Background: bg, StretchFactor: 100, Layout: HBox{MarginsZero: true, SpacingZero: true}},
		}
	default:
		u.nav = &navBar{th: u.th, vertical: true, items: u.sections, onSelect: func(i int) { u.openSection(u.sections[i]) }}
		body = []Widget{Composite{
			StretchFactor: 100,
			Layout:        HBox{MarginsZero: true, SpacingZero: true},
			Children: []Widget{
				Composite{
					Background: SolidColorBrush{Color: u.th.navBg},
					MinSize:    Size{Width: 220},
					MaxSize:    Size{Width: 220, Height: 100000},
					Layout:     VBox{Margins: Margins{Left: 4, Top: 8, Right: 0, Bottom: 4}},
					Children:   u.sidebar(),
				},
				Composite{AssignTo: &u.pageCom, Background: bg, StretchFactor: 100, Layout: HBox{MarginsZero: true, SpacingZero: true}},
			},
		}}
	}
	body = append(body, u.footer())

	var winFont Font
	icon := u.appIcon
	if u.th.ident {
		winFont = Font{Family: fontBody, PointSize: 10}
		if u.logoIcon != nil {
			icon = u.logoIcon
		}
	}
	err := MainWindow{
		AssignTo:   &u.mw,
		Title:      platform.AppName,
		Icon:       icon,
		Font:       winFont,
		Background: bg,
		Size:       Size{Width: 1000, Height: 700},
		MinSize:    Size{Width: 760, Height: 540},
		Layout:     VBox{MarginsZero: true, SpacingZero: true},
		Visible:    false,
		Children:   body,
	}.Create()
	if err != nil {
		return err
	}
	// MainWindow crea sempre una barra degli strumenti vuota che copre la
	// parte alta della finestra: non la usiamo, quindi la nascondiamo.
	if tb := u.mw.ToolBar(); tb != nil {
		u.mw.SetToolBar(nil)
		tb.Dispose()
	}
	// Anche il menu vuoto occuperebbe una riga.
	win.SetMenu(u.mw.Handle(), 0)
	if u.nav == nil || u.th.nav == "tabs" {
		u.nav = nil
	} else {
		first := u.sections[0]
		if !u.setupDone() {
			// Al primo avvio, finché mancano passi indispensabili, si apre la guida.
			first = u.sections[len(u.sections)-1]
		}
		u.openSection(first)
	}
	// Chiudere la finestra la nasconde: l'app resta nella tray per i backup pianificati.
	// walk per impostazione predefinita chiude l'intera applicazione quando si
	// chiude la finestra principale, anche se l'evento Closing la annulla.
	u.mw.SetExitOnClose(false)
	u.mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		if !u.quitting {
			*canceled = true
			u.mw.Hide()
			// La prima volta spiega dove è finita l'app: su Windows 11 l'icona
			// nuova sta spesso nascosta sotto la freccia ^ vicino all'orologio.
			if !u.trayHintShown && u.ni != nil {
				u.trayHintShown = true
				_ = u.ni.ShowInfo(platform.AppName+" è ancora attivo",
					"Continua a fare i backup da qui, vicino all'orologio. Se non vedi l'icona, cercala sotto la freccia ^. Per chiuderlo davvero usa Esci dal menu dell'icona.")
			}
		}
	})
	return nil
}

// sidebar restituisce il contenuto della colonna del menu.
func (u *ui) sidebar() []Widget {
	if !u.th.ident {
		return []Widget{u.navWidget(u.nav)}
	}
	return []Widget{
		// Logo e nome come nell'intestazione di rondochat.com.
		Composite{MaxSize: Size{Width: 220, Height: 80}, Layout: HBox{Margins: Margins{Left: 14, Top: 12, Right: 8, Bottom: 22}, Spacing: 10}, Children: []Widget{
			logoWidget(40, u.th.navBg),
			Composite{MinSize: Size{Width: 140}, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{
				Label{Text: "Rondo Backup", Font: Font{Family: fontBody, PointSize: 15, Bold: true}, TextColor: u.th.navText},
				Label{Text: "Backup cifrato", Font: Font{Family: fontBody, PointSize: 9}, TextColor: u.th.accent},
			}},
			HSpacer{},
		}},
		Composite{StretchFactor: 100, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{u.navWidget(u.nav)}},
	}
}

// footer è la riga in fondo alla finestra con versione e scelta dello stile.
func (u *ui) footer() Widget {
	var labels []string
	cur := 0
	for i, t := range themes {
		labels = append(labels, t.label)
		if t == u.th {
			cur = i
		}
	}
	var cb *walk.ComboBox
	var bg Brush
	if u.th.cards {
		bg = SolidColorBrush{Color: u.th.bg}
	}
	return Composite{
		Background: bg,
		Layout:     HBox{Margins: Margins{Left: 12, Top: 4, Right: 12, Bottom: 6}},
		Children: []Widget{
			Label{Text: platform.AppName + " " + u.a.Version, TextColor: walk.RGB(0x70, 0x70, 0x70)},
			HSpacer{},
			Label{Text: "Stile della finestra:"},
			ComboBox{
				AssignTo:     &cb,
				Model:        labels,
				CurrentIndex: cur,
				OnCurrentIndexChanged: func() {
					i := cb.CurrentIndex()
					if i < 0 || themes[i] == u.th {
						return
					}
					t := themes[i]
					u.wapp.Synchronize(func() { u.switchTheme(t) })
				},
			},
		},
	}
}

// switchTheme salva lo stile scelto e ricrea la finestra.
func (u *ui) switchTheme(t *theme) {
	_ = u.a.UpdateConfig(func(c *config.Config) error { c.UIStyle = t.id; return nil })
	u.rebuildWindow(t)
}

// rebuildWindow ricrea la finestra da zero, visibile solo se lo era prima.
func (u *ui) rebuildWindow(t *theme) {
	old := u.mw
	visible := old.Visible()
	bounds := old.BoundsPixels()
	if u.curSec != nil && u.curSec.onClose != nil {
		u.curSec.onClose()
	}
	u.pageInit, u.pageRefresh = nil, nil
	u.th = t
	if err := u.buildWindow(); err != nil {
		u.a.Logf("finestra: %v", err)
		u.mw = old
		return
	}
	u.quitting = true
	old.Dispose()
	u.quitting = false
	_ = u.mw.SetBoundsPixels(bounds)
	u.lastSt = -1
	u.refresh()
	if visible {
		u.mw.Show()
		_ = u.mw.Activate()
	}
}

func (u *ui) openSection(sec *section) {
	if u.pageCom == nil || (u.curSec == sec && u.curPage != nil) {
		return
	}
	u.pageCom.SetSuspended(true)
	defer u.pageCom.SetSuspended(false)
	if u.curPage != nil {
		if u.curSec != nil && u.curSec.onClose != nil {
			u.curSec.onClose()
		}
		u.pageInit, u.pageRefresh = nil, nil
		u.curPage.SetVisible(false)
		_ = u.curPage.SetParent(nil)
		u.curPage.Dispose()
		u.curPage = nil
	}
	// La pagina sta in un'area scorrevole: se la finestra è più bassa del
	// contenuto compare la barra di scorrimento, invece di allungare la finestra.
	var page *walk.ScrollView
	var bg Brush
	if u.th.cards {
		bg = SolidColorBrush{Color: u.th.bg}
	}
	// Senza HorizontalFixed: con la sola barra verticale la ScrollView non si
	// allarga e la finestra resterebbe con dei vuoti ai lati.
	err := ScrollView{
		AssignTo:   &page,
		Background: bg,
		Layout:     u.pageLayout(),
		Children:   sec.build(),
	}.Create(NewBuilder(u.pageCom))
	if err != nil {
		u.a.Logf("pagina %q: %v", sec.title, err)
		return
	}
	u.curPage, u.curSec = page, sec
	for i, s := range u.sections {
		if s == sec && u.nav != nil {
			u.nav.select_(i)
		}
	}
	if u.pageInit != nil {
		u.pageInit()
	}
	u.refresh()
}

// webWidgets è una pagina segnaposto che apre la stessa schermata nel pannello web.
func (u *ui) showWindow() {
	if u.vaultDlg != nil {
		// La finestra principale si apre da sola dopo il codice.
		win.ShowWindow(u.vaultDlg.Handle(), win.SW_SHOWNORMAL)
		u.vaultDlg.BringToTop()
		win.SetForegroundWindow(u.vaultDlg.Handle())
		return
	}
	if u.a.View() == app.ViewLocked {
		u.askVaultCode()
		return
	}
	u.refresh()
	if !u.shownOnce {
		u.shownOnce = true
		_ = u.mw.SetSize(walk.Size{Width: 1000, Height: 700})
		centerOnScreen(u.mw)
	}
	u.mw.Show()
	if win.IsIconic(u.mw.Handle()) {
		win.ShowWindow(u.mw.Handle(), win.SW_RESTORE)
	}
	u.mw.BringToTop()
	_ = u.mw.Activate()
}

// centerOnScreen mette una finestra al centro dell'area di lavoro principale.
func centerOnScreen(f walk.Form) {
	wa := walk.PrimaryMonitor().WorkArea() // in pixel
	b := f.BoundsPixels()
	if b.Width > wa.Width {
		b.Width = wa.Width
	}
	if b.Height > wa.Height {
		b.Height = wa.Height
	}
	_ = f.SetBoundsPixels(walk.Rectangle{X: wa.X + (wa.Width-b.Width)/2, Y: wa.Y + (wa.Height-b.Height)/3, Width: b.Width, Height: b.Height})
}

// dialogOwner restituisce la finestra principale se visibile; altrimenti nil,
// così la finestra di dialogo compare al centro dello schermo e sulla barra delle applicazioni.
func (u *ui) dialogOwner() walk.Form {
	if u.mw != nil && u.mw.Visible() {
		return u.mw
	}
	return nil
}
