//go:build windows

package gui

import (
	"math"
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"github.com/tailscale/win"

	"rondobackup/internal/platform"
)

// askVaultCode chiede il codice che apre RondoBackup e l'unità cifrata, poi
// mostra la finestra principale. Qualunque codice la apre: cosa si vede lo
// decide app.View.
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
		unlocked bool
		// Bottoni invisibili: servono solo perché Invio e Esc funzionino.
		enterBtn, escBtn *walk.PushButton
	)
	okBtn := &pill{text: "Sblocca", fg: rondoBianco, bg: rondoNotte}
	cancel := &pill{text: "Non ora", fg: rondoNotte, outlined: true}
	drive := platform.VaultMountPoint(vs.Drive)

	setMsg := func(text string, isErr bool) {
		_ = msg.SetText(text)
		if isErr {
			msg.SetTextColor(walk.RGB(0x5C, 0x0A, 0x0A))
		} else {
			msg.SetTextColor(rondoNotte)
		}
	}
	lockedFor := func() time.Duration {
		st := u.a.VaultStatus()
		if d := time.Until(st.LockedUntil); d > 0 {
			return d
		}
		return 0
	}

	busy := false
	try := func() {
		if busy {
			return
		}
		if d := lockedFor(); d > 0 {
			setMsg("Troppi codici errati: riprova tra "+Duration(d)+".", true)
			return
		}
		c := code.Text()
		if c == "" {
			setMsg("Inserisci il codice.", true)
			return
		}
		busy = true
		okBtn.setEnabled(false)
		code.SetEnabled(false)
		setMsg("Verifica del codice…", false)
		go func() {
			err := u.a.VaultUnlock(c)
			u.wapp.Synchronize(func() {
				busy = false
				if err == nil {
					unlocked = true
					dlg.Accept()
					return
				}
				okBtn.setEnabled(true)
				code.SetEnabled(true)
				_ = code.SetText("")
				code.SetFocus()
				setMsg(err.Error(), true)
				u.refresh()
			})
		}()
	}
	okBtn.onClick = try
	cancel.onClick = func() {
		if !busy {
			dlg.Cancel()
		}
	}

	ring := &lockRing{drive: drive}
	err := Dialog{
		AssignTo:      &dlg,
		DefaultButton: &enterBtn,
		CancelButton:  &escBtn,
		Title:         platform.AppName + " – Sblocco",
		Icon:          u.logoIcon,
		Background:    SolidColorBrush{Color: rondoVerde},
		Font:          Font{Family: fontBody, PointSize: 10},
		MinSize:       Size{Width: 680, Height: 390},
		Layout:        HBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{
			Composite{
				Layout: VBox{Margins: Margins{Left: 34, Top: 26, Right: 10, Bottom: 26}, Spacing: 10},
				Children: []Widget{
					Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
						logoWidget(32, rondoVerde),
						Label{Text: "Rondo Backup", Font: Font{Family: fontBody, PointSize: 13, Bold: true}, TextColor: rondoNotte},
						HSpacer{},
					}},
					Label{Text: "Inserisci il codice.", Font: Font{Family: fontHeavy, PointSize: 28}, TextColor: rondoNotte},
					Label{Text: "Serve per aprire RondoBackup e l'unità " + drive + "\nSenza codice i backup continuano in sottofondo.", Font: Font{Family: fontBody, PointSize: 11}, TextColor: rondoNotte},
					Label{Text: "Codice di sblocco", Font: Font{Family: fontBody, PointSize: 10, Bold: true}, TextColor: rondoNotte},
					LineEdit{
						AssignTo: &code, PasswordMode: true,
						Font:    Font{Family: fontBody, PointSize: 14},
						MinSize: Size{Width: 300}, MaxSize: Size{Width: 340},
					},
					Label{AssignTo: &msg, Text: " ", MinSize: Size{Width: 300, Height: 36}, TextColor: rondoNotte},
					Composite{Layout: HBox{MarginsZero: true, Spacing: 12}, Children: []Widget{
						okBtn.widget(130),
						cancel.widget(120),
						HSpacer{},
						PushButton{AssignTo: &enterBtn, Visible: false, OnClicked: try},
						PushButton{AssignTo: &escBtn, Visible: false, OnClicked: func() { cancel.onClick() }},
					}},
					VSpacer{},
				},
			},
			ring.widget(),
		},
	}.Create(u.dialogOwner())
	if err != nil {
		u.a.Logf("finestra del codice: %v", err)
		return
	}
	// Visible: false non basta mentre la finestra non è ancora mostrata.
	for _, b := range []*walk.PushButton{enterBtn, escBtn} {
		win.ShowWindow(b.Handle(), win.SW_HIDE)
	}
	if u.dialogOwner() == nil {
		dlg.Starting().Attach(func() { centerOnScreen(dlg) })
	}
	code.SetFocus()
	u.vaultDlg = dlg
	defer func() { u.vaultDlg = nil }()
	dlg.Run()
	u.vaultDlg = nil
	u.refresh()
	if unlocked {
		// Dopo la ricostruzione avviata da refresh.
		u.wapp.Synchronize(u.showWindow)
	}
}

// lockRing è il cerchio a destra della finestra del codice, tagliato dal
// bordo come nella prima schermata di rondochat.com: i tondi colorati e un
// posto libero tratteggiato; al centro la lettera dell'unità.
type lockRing struct {
	cw    *walk.CustomWidget
	drive string
	big   *walk.Font
	seat  *walk.Font
}

func (r *lockRing) widget() Widget {
	r.big, _ = walk.NewFont(fontHeavy, 30, 0)
	r.seat, _ = walk.NewFont(fontHeavy, 14, 0)
	return Composite{
		MinSize: Size{Width: 250}, MaxSize: Size{Width: 250, Height: 100000},
		Layout: HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo: &r.cw, PaintPixels: r.paint, InvalidatesOnResize: true, ClearsBackground: true,
		}},
	}
}

func (r *lockRing) paint(c *walk.Canvas, _ walk.Rectangle) error {
	b := r.cw.ClientBoundsPixels()
	px := func(v float64) float64 { return v * float64(c.DPI()) / 96 }
	g := newAA(b.Width, b.Height, rondoVerde)

	cx, cy := float64(b.Width)-px(40), float64(b.Height)/2
	outer := px(165)
	ring := px(56)
	g.circle(rondoNotte, cx, cy, outer)
	g.circle(rondoVerde, cx, cy, outer-ring)
	mid := outer - ring/2
	// Angoli sullo schermo (0 = destra, 90 = in basso): il centro del cerchio
	// è vicino al bordo destro, quindi i posti visibili sono a sinistra.
	at := func(deg float64) (float64, float64) {
		a := deg * math.Pi / 180
		return cx + mid*math.Cos(a), cy + mid*math.Sin(a)
	}
	for _, s := range []struct {
		deg float64
		col walk.Color
	}{{272, rondoBianco}, {228, rondoGiallo}, {138, rondoLilla}, {95, rondoCorallo}} {
		x, y := at(s.deg)
		g.circle(s.col, x, y, px(26))
	}
	// Il posto libero: un tondo tratteggiato con il punto di domanda.
	qx, qy := at(183)
	g.circle(rondoVerde, qx, qy, px(30))
	g.dashedRing(rondoNotte, qx, qy, px(26), px(2.5), 14)
	g.blit(c, 0, 0)

	_ = c.DrawTextPixels("?", r.seat, rondoNotte, walk.Rectangle{X: int(qx - px(26)), Y: int(qy - px(26)), Width: int(px(52)), Height: int(px(52))}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	_ = c.DrawTextPixels(r.drive, r.big, rondoNotte, walk.Rectangle{X: int(cx - outer + ring), Y: int(cy - px(30)), Width: int(2 * (outer - ring)), Height: int(px(60))}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}
