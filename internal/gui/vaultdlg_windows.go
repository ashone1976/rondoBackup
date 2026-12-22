//go:build windows

package gui

import (
	"math"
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
		unlocked bool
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
		AssignTo:   &dlg,
		Title:      platform.AppName + " – Unità cifrata",
		Icon:       u.logoIcon,
		Background: SolidColorBrush{Color: rondoVerde},
		Font:       Font{Family: fontBody, PointSize: 10},
		MinSize:    Size{Width: 680, Height: 390},
		Layout:     HBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{
			Composite{
				Layout: VBox{Margins: Margins{Left: 34, Top: 26, Right: 10, Bottom: 26}, Spacing: 10},
				Children: []Widget{
					Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
						ImageView{Image: u.logo, Mode: ImageViewModeZoom, MinSize: Size{Width: 32, Height: 32}, MaxSize: Size{Width: 32, Height: 32}},
						Label{Text: "Rondo Backup", Font: Font{Family: fontBody, PointSize: 13, Bold: true}, TextColor: rondoNotte},
						HSpacer{},
					}},
					Label{Text: "Apri la tua unità.", Font: Font{Family: fontHeavy, PointSize: 28}, TextColor: rondoNotte},
					Label{Text: "Inserisci il codice di sblocco per aprire l'unità cifrata (" + drive + ").\nSenza codice i backup continuano, ma l'unità resta chiusa.", Font: Font{Family: fontBody, PointSize: 11}, TextColor: rondoNotte},
					Label{Text: "Codice di sblocco", Font: Font{Family: fontBody, PointSize: 10, Bold: true}, TextColor: rondoNotte},
					LineEdit{
						AssignTo: &code, PasswordMode: true,
						Font:    Font{Family: fontBody, PointSize: 14},
						MinSize: Size{Width: 300}, MaxSize: Size{Width: 340},
						OnKeyPress: func(k walk.Key) {
							switch k {
							case walk.KeyReturn:
								try()
							case walk.KeyEscape:
								cancel.onClick()
							}
						},
					},
					Label{AssignTo: &msg, Text: " ", MinSize: Size{Width: 300, Height: 36}, TextColor: rondoNotte},
					Composite{Layout: HBox{MarginsZero: true, Spacing: 12}, Children: []Widget{
						okBtn.widget(130),
						cancel.widget(120),
						HSpacer{},
					}},
					VSpacer{},
				},
			},
			ring.widget(),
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
	fill := func(col walk.Color, x, y, rad float64) {
		br, err := walk.NewSolidColorBrush(col)
		if err != nil {
			return
		}
		defer br.Dispose()
		_ = c.FillEllipsePixels(br, walk.Rectangle{X: int(x - rad), Y: int(y - rad), Width: int(2 * rad), Height: int(2 * rad)})
	}
	fill(rondoVerde, float64(b.Width)/2, float64(b.Height)/2, float64(b.Width+b.Height))

	cx, cy := float64(b.Width)-px(40), float64(b.Height)/2
	outer := px(165)
	ring := px(56)
	fill(rondoNotte, cx, cy, outer)
	fill(rondoVerde, cx, cy, outer-ring)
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
		fill(s.col, x, y, px(26))
	}
	// Il posto libero: un tondo tratteggiato con il punto di domanda.
	qx, qy := at(183)
	fill(rondoVerde, qx, qy, px(30))
	if pen, err := walk.NewGeometricPen(walk.PenDash|walk.PenCapFlat, int(px(3)), mustBrush(rondoNotte)); err == nil {
		_ = c.DrawEllipsePixels(pen, walk.Rectangle{X: int(qx - px(26)), Y: int(qy - px(26)), Width: int(px(52)), Height: int(px(52))})
		pen.Dispose()
	}
	_ = c.DrawTextPixels("?", r.seat, rondoNotte, walk.Rectangle{X: int(qx - px(26)), Y: int(qy - px(26)), Width: int(px(52)), Height: int(px(52))}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)

	_ = c.DrawTextPixels(r.drive, r.big, rondoNotte, walk.Rectangle{X: int(cx - outer + ring), Y: int(cy - px(30)), Width: int(2 * (outer - ring)), Height: int(px(60))}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}
