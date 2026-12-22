//go:build windows

package gui

import (
	"fmt"
	"math"
	"strconv"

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
	names []string // etichetta di ogni lavoro attivo: il numero della riga in tabella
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
			MinSize:             Size{Width: dialSize96, Height: dialSize96},
			MaxSize:             Size{Width: dialSize96, Height: dialSize96},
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

// seatColor è il colore del tondo di un lavoro secondo l'ultimo esito.
func seatColor(code string, phase int) walk.Color {
	switch code {
	case "ok":
		return rondoBianco
	case "warning":
		return rondoGiallo
	case "error":
		return rondoCorallo
	case "running":
		if phase%2 == 1 {
			return rondoVerde
		}
		return rondoMenta
	}
	return rondoLilla
}

// badgeColumn è la colonna del tondo numerato nella tabella dei lavori.
func badgeColumn(on bool) []TableViewColumn {
	if !on {
		return nil
	}
	return []TableViewColumn{{Title: "", Width: 34}}
}

var badgeFont *walk.Font

// paintBadge disegna nella tabella lo stesso tondo del cerchio, così si
// capisce quale lavoro è quale.
func paintBadge(s *walk.CellStyle, r jobRow, num int) {
	c := s.Canvas()
	if c == nil {
		return
	}
	if badgeFont == nil {
		badgeFont, _ = walk.NewFont(fontHeavy, 8, 0)
	}
	b := s.BoundsPixels()
	dpi := c.DPI()
	// Per la prima colonna Windows passa i limiti dell'intera riga: la
	// larghezza della colonna la calcoliamo noi.
	w := walk.IntFrom96DPI(34, dpi)
	if bg, err := walk.NewSolidColorBrush(s.BackgroundColor); err == nil {
		_ = c.FillRectanglePixels(bg, walk.Rectangle{X: b.X, Y: b.Y, Width: w, Height: b.Height})
		bg.Dispose()
	}
	d := walk.IntFrom96DPI(18, dpi)
	if d > b.Height-2 {
		d = b.Height - 2
	}
	rc := walk.Rectangle{X: b.X + (w-d)/2, Y: b.Y + (b.Height-d)/2, Width: d, Height: d}
	col := seatColor(r.statusCode, 0)
	if !r.enabled {
		col = walk.RGB(0xE4, 0xE8, 0xEC)
	}
	br, err := walk.NewSolidColorBrush(col)
	if err != nil {
		return
	}
	defer br.Dispose()
	_ = c.FillEllipsePixels(br, rc)
	if col == rondoBianco {
		// Il bianco su fondo bianco ha bisogno di un bordo.
		if pen, err := walk.NewCosmeticPen(walk.PenSolid, rondoNotte); err == nil {
			_ = c.DrawEllipsePixels(pen, rc)
			pen.Dispose()
		}
	}
	_ = c.DrawTextPixels(strconv.Itoa(num), badgeFont, rondoNotte, rc, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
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
	n := len(d.codes)
	if n > 1 {
		// Con tanti lavori i tondi si rimpiccioliscono per non sovrapporsi.
		if m := mid * math.Sin(math.Pi/float64(n)) * 0.92; m < seatR {
			seatR = math.Max(m, float64(px(7)))
		}
	}

	// L'anello scuro.
	fill(rondoNotte, cx, cy, outer)
	fill(rondoVerde, cx, cy, outer-ring)

	// Un tondo per lavoro, a partire dall'alto in senso orario.
	ok := 0
	for i, code := range d.codes {
		a := float64(i) * 2 * math.Pi / float64(n)
		if n > 1 {
			a -= math.Pi / float64(n) / 2 // un po' sfalsati, come nel cerchio del sito
		}
		x, y := cx+mid*math.Sin(a), cy-mid*math.Cos(a)
		if code == "ok" || code == "warning" {
			ok++
		}
		fill(seatColor(code, d.phase), x, y, seatR)
		_ = c.DrawTextPixels(d.names[i], d.seat, rondoNotte,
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
