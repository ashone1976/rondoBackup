//go:build windows

package gui

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/app"
)

// dial è il "cerchio" della Panoramica, ripreso da rondochat.com: un anello
// scuro con un tondo per ogni lavoro di backup, colorato secondo l'ultimo
// esito (bianco riuscito, giallo avvisi, corallo errore, lilla mai eseguito).
// Al centro quanti lavori sono a posto.
type dial struct {
	cw    *walk.CustomWidget
	th    *theme
	codes []string // esito di ogni lavoro attivo
	names []string // nome di ogni lavoro attivo, per le iniziali
	run   bool
	phase int // per far pulsare il lavoro in corso

	big, small, seat *walk.Font
}

const dialSize96 = 176

func (u *ui) dialWidget(d *dial) Widget {
	d.big, _ = walk.NewFont(fontHeavy, 22, 0)
	d.small, _ = walk.NewFont(fontBody, 9, 0)
	d.seat, _ = walk.NewFont(fontHeavy, 9, 0)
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

func (d *dial) set(codes, names []string, running bool) {
	changed := running || d.run != running || len(codes) != len(d.codes)
	for i := range codes {
		if !changed && (codes[i] != d.codes[i] || names[i] != d.names[i]) {
			changed = true
		}
	}
	d.codes, d.names, d.run = codes, names, running
	if running {
		d.phase++
	}
	if changed && d.cw != nil && !d.cw.IsDisposed() {
		_ = d.cw.Invalidate()
	}
}

// initials restituisce due lettere per il tondo di un lavoro ("Foto" → "FO").
func initials(name string) string {
	var out []rune
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, unicode.ToUpper(r))
			if len(out) == 2 {
				break
			}
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return strings.ToUpper(string(out))
}

func (d *dial) paint(c *walk.Canvas, _ walk.Rectangle) error {
	dpi := c.DPI()
	px := func(v float64) int { return int(v * float64(dpi) / 96) }
	b := d.cw.ClientBoundsPixels()
	fill := func(col walk.Color, cx, cy, r float64) {
		br, err := walk.NewSolidColorBrush(col)
		if err != nil {
			return
		}
		defer br.Dispose()
		_ = c.FillEllipsePixels(br, walk.Rectangle{X: int(cx - r), Y: int(cy - r), Width: int(2 * r), Height: int(2 * r)})
	}
	bg, _ := walk.NewSolidColorBrush(rondoVerde)
	defer bg.Dispose()
	_ = c.FillRectanglePixels(bg, walk.Rectangle{Width: b.Width, Height: b.Height})

	cx, cy := float64(b.Width)/2, float64(b.Height)/2
	seatR := float64(px(17))
	outer := math.Min(cx, cy) - seatR*0.35
	ring := outer * 0.30 // spessore dell'anello
	mid := outer - ring/2

	// L'anello scuro.
	fill(rondoNotte, cx, cy, outer)
	fill(rondoVerde, cx, cy, outer-ring)

	// Un tondo per lavoro, a partire dall'alto in senso orario.
	n := len(d.codes)
	ok := 0
	for i, code := range d.codes {
		a := float64(i) * 2 * math.Pi / float64(n)
		if n > 1 {
			a -= math.Pi / float64(n) / 2 // un po' sfalsati, come nel cerchio del sito
		}
		x, y := cx+mid*math.Sin(a), cy-mid*math.Cos(a)
		col := rondoLilla
		switch code {
		case "ok":
			col = rondoBianco
			ok++
		case "warning":
			col = rondoGiallo
			ok++
		case "error":
			col = rondoCorallo
		case "running":
			col = rondoMenta
			if d.phase%2 == 1 {
				col = rondoVerde
			}
		}
		fill(col, x, y, seatR)
		_ = c.DrawTextPixels(initials(d.names[i]), d.seat, rondoNotte,
			walk.Rectangle{X: int(x - seatR), Y: int(y - seatR), Width: int(2 * seatR), Height: int(2 * seatR)},
			walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	}

	// Al centro: lavori a posto su totale.
	text, sub := fmt.Sprintf("%d di %d", ok, n), "a posto"
	if n == 0 {
		text, sub = "0", "lavori"
	}
	_ = c.DrawTextPixels(text, d.big, rondoNotte, walk.Rectangle{X: 0, Y: int(cy) - px(20), Width: b.Width, Height: px(30)}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	_ = c.DrawTextPixels(sub, d.small, rondoNotte, walk.Rectangle{X: 0, Y: int(cy) + px(9), Width: b.Width, Height: px(18)}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}

// bandWidgets è la fascia verde in cima alla Panoramica, come la prima
// schermata di rondochat.com: frase grande a sinistra, cerchio a destra.
func (u *ui) bandWidgets() Widget {
	o := &u.ov
	o.dial = &dial{th: u.th}
	return Composite{
		Background: SolidColorBrush{Color: rondoVerde},
		Layout:     HBox{Margins: Margins{Left: 30, Top: 14, Right: 22, Bottom: 14}, Spacing: 18},
		Children: []Widget{
			Composite{Layout: VBox{MarginsZero: true, Spacing: 4}, Children: []Widget{
				VSpacer{},
				Label{AssignTo: &o.statusLbl, Font: Font{Family: fontHeavy, PointSize: 30}, TextColor: rondoNotte},
				Label{AssignTo: &o.bandLine1, Font: Font{Family: fontBody, PointSize: 11}, TextColor: rondoNotte},
				Label{AssignTo: &o.bandLine2, Font: Font{Family: fontBody, PointSize: 11}, TextColor: rondoNotte},
				Label{AssignTo: &o.setupLbl, Visible: false, Font: Font{Family: fontBody, PointSize: 11, Bold: true}, TextColor: rondoNotte},
				VSpacer{},
			}},
			HSpacer{},
			u.dialWidget(o.dial),
		},
	}
}

// bandHeadline è la frase grande della fascia, secondo lo stato complessivo.
func bandHeadline(st app.Status) string {
	switch st {
	case app.StatusRunning:
		return "Backup in corso."
	case app.StatusError:
		return "Serve attenzione."
	case app.StatusSetup:
		return "Da configurare."
	}
	return "Al sicuro."
}
