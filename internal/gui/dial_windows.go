//go:build windows

package gui

import (
	"fmt"
	"math"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/app"
)

// Colori dei segnali sulla fascia scura (stile Caveau).
var (
	sigOK    = walk.RGB(0x6F, 0xCF, 0x97)
	sigWarn  = walk.RGB(0xF2, 0xB8, 0x4B)
	sigErr   = walk.RGB(0xFF, 0x6B, 0x5E)
	sigIdle  = walk.RGB(0x3E, 0x6E, 0x7A)
	sigRun   = walk.RGB(0xFF, 0xFF, 0xFF)
	bandText = walk.RGB(0xFF, 0xFF, 0xFF)
	bandSub  = walk.RGB(0xB9, 0xD2, 0xD7)
)

// dial è il quadrante a combinazione: una tacca per ogni lavoro, colorata
// secondo l'ultimo esito; al centro quanti lavori sono riusciti.
type dial struct {
	cw    *walk.CustomWidget
	th    *theme
	codes []string // esito di ogni lavoro attivo
	run   bool
	phase int // per la tacca del lavoro in corso

	big, small *walk.Font
}

const dialSize96 = 118

func (u *ui) dialWidget(d *dial) Widget {
	d.big, _ = walk.NewFont("Bahnschrift SemiBold", 20, 0)
	d.small, _ = walk.NewFont("Bahnschrift Light", 8, 0)
	return Composite{
		MinSize: Size{Width: dialSize96, Height: dialSize96},
		MaxSize: Size{Width: dialSize96, Height: dialSize96},
		Layout:  HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo:            &d.cw,
			PaintPixels:         d.paint,
			InvalidatesOnResize: true,
			ClearsBackground:    true,
		}},
	}
}

func (d *dial) set(codes []string, running bool) {
	changed := running || d.run != running || len(codes) != len(d.codes)
	for i := range codes {
		if !changed && codes[i] != d.codes[i] {
			changed = true
		}
	}
	d.codes, d.run = codes, running
	if running {
		d.phase++
	}
	if changed && d.cw != nil && !d.cw.IsDisposed() {
		_ = d.cw.Invalidate()
	}
}

func (d *dial) paint(c *walk.Canvas, _ walk.Rectangle) error {
	dpi := c.DPI()
	px := func(v float64) int { return int(v * float64(dpi) / 96) }
	b := d.cw.ClientBoundsPixels()
	bg, _ := walk.NewSolidColorBrush(d.th.navBg)
	defer bg.Dispose()
	_ = c.FillRectanglePixels(bg, walk.Rectangle{Width: b.Width, Height: b.Height})

	cx, cy := float64(b.Width)/2, float64(b.Height)/2
	r := math.Min(cx, cy) - float64(px(2))

	// Disco del quadrante.
	face, _ := walk.NewSolidColorBrush(d.th.cardBg)
	defer face.Dispose()
	_ = c.FillEllipsePixels(face, walk.Rectangle{X: int(cx - r), Y: int(cy - r), Width: int(2 * r), Height: int(2 * r)})

	line := func(col walk.Color, width int, a, r1, r2 float64) {
		br, err := walk.NewSolidColorBrush(col)
		if err != nil {
			return
		}
		defer br.Dispose()
		pen, err := walk.NewGeometricPen(walk.PenSolid|walk.PenCapFlat, width, br)
		if err != nil {
			return
		}
		defer pen.Dispose()
		s, co := math.Sin(a), math.Cos(a)
		_ = c.DrawLinePixels(pen,
			walk.Point{X: int(cx + r1*s), Y: int(cy - r1*co)},
			walk.Point{X: int(cx + r2*s), Y: int(cy - r2*co)})
	}

	// Tacche minori, come la ghiera di una cassaforte.
	for i := 0; i < 60; i++ {
		a := float64(i) * 2 * math.Pi / 60
		l := 0.06
		if i%5 == 0 {
			l = 0.11
		}
		line(sigIdle, px(1), a, r*(0.93-l), r*0.93)
	}

	// Una tacca spessa per ogni lavoro, distribuite sulla ghiera.
	n := len(d.codes)
	for i, code := range d.codes {
		a := float64(i) * 2 * math.Pi / float64(n)
		col := sigIdle
		switch code {
		case "ok":
			col = sigOK
		case "warning":
			col = sigWarn
		case "error":
			col = sigErr
		case "running":
			col = sigRun
			if d.phase%2 == 1 {
				col = sigOK
			}
		}
		line(col, px(5), a, r*0.66, r*0.93)
	}

	// Indice in ottone in alto, come il riferimento di una combinazione.
	tri, _ := walk.NewSolidColorBrush(d.th.accent)
	defer tri.Dispose()
	_ = c.FillRectanglePixels(tri, walk.Rectangle{X: int(cx) - px(1.5), Y: int(cy-r) - px(1), Width: px(3), Height: px(7)})

	// Al centro: lavori riusciti su totale.
	ok := 0
	for _, code := range d.codes {
		if code == "ok" || code == "warning" {
			ok++
		}
	}
	text := fmt.Sprintf("%d/%d", ok, n)
	if n == 0 {
		text = "–"
	}
	_ = c.DrawTextPixels(text, d.big, bandText, walk.Rectangle{X: 0, Y: int(cy) - px(18), Width: b.Width, Height: px(30)}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	_ = c.DrawTextPixels("lavori", d.small, bandSub, walk.Rectangle{X: 0, Y: int(cy) + px(10), Width: b.Width, Height: px(16)}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}

// band è la fascia di stato in cima alla Panoramica nello stile Caveau.
func (u *ui) bandWidgets() Widget {
	o := &u.ov
	o.dial = &dial{th: u.th}
	return Composite{
		Background: SolidColorBrush{Color: u.th.navBg},
		Layout:     HBox{Margins: Margins{Left: 22, Top: 18, Right: 22, Bottom: 18}, Spacing: 22},
		Children: []Widget{
			u.dialWidget(o.dial),
			Composite{Layout: VBox{MarginsZero: true, Spacing: 4}, Children: []Widget{
				VSpacer{},
				Label{AssignTo: &o.statusLbl, Font: Font{Family: "Bahnschrift SemiBold", PointSize: 24}, TextColor: bandText},
				Label{AssignTo: &o.bandLine1, Font: Font{Family: "Segoe UI", PointSize: 10}, TextColor: bandSub},
				Label{AssignTo: &o.bandLine2, Font: Font{Family: "Segoe UI", PointSize: 10}, TextColor: bandSub},
				Label{AssignTo: &o.setupLbl, Visible: false, Font: Font{Family: "Segoe UI", PointSize: 10}, TextColor: sigWarn},
				VSpacer{},
			}},
			HSpacer{},
		},
	}
}

// bandHeadline è la frase grande della fascia, secondo lo stato complessivo.
func bandHeadline(st app.Status) string {
	switch st {
	case app.StatusRunning:
		return "Backup in corso"
	case app.StatusError:
		return "Serve attenzione"
	case app.StatusSetup:
		return "Da configurare"
	}
	return "Al sicuro"
}
