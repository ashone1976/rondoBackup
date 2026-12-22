//go:build windows

package gui

import (
	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"
)

// theme descrive uno stile della finestra.
type theme struct {
	id, label string
	// nav: "side" (menu a sinistra), "top" (barra in alto), "tabs" (schede classiche)
	nav string
	// cards: sezioni come riquadri bianchi invece delle cornici classiche
	cards bool

	bg, navBg, cardBg, accent, text, muted, line walk.Color
	// navText e navMuted: colori del testo nel menu (chiari su fondo scuro).
	navText, navMuted walk.Color
	// ident: identità Rondo (fascia di stato con il cerchio dei lavori, carattere Gabarito).
	ident bool
}

var themes = []*theme{
	{
		// I colori e il carattere di rondochat.com: notte, verde Rondo e i
		// colori dei cerchi (bianco, giallo, corallo, lilla).
		id: "rondo", label: "Rondo", nav: "side", cards: true, ident: true,
		bg: rondoBianco, navBg: rondoNotte, cardBg: rondoVerde,
		accent: rondoVerde, text: rondoNotte, muted: rondoTesto, line: rondoMenta,
		navText: rondoBianco, navMuted: walk.RGB(0xA9, 0xB6, 0xC6),
	},
	{
		id: "moderno", label: "Moderno (menu a sinistra)", nav: "side", cards: true,
		bg: walk.RGB(0xF3, 0xF3, 0xF3), navBg: walk.RGB(0xF3, 0xF3, 0xF3), cardBg: walk.RGB(0xFF, 0xFF, 0xFF),
		accent: walk.RGB(0x00, 0x67, 0xC0), text: walk.RGB(0x1A, 0x1A, 0x1A), muted: walk.RGB(0x5F, 0x5F, 0x5F), line: walk.RGB(0xE5, 0xE5, 0xE5),
	},
	{
		id: "barra", label: "Barra in alto con icone", nav: "top", cards: true,
		bg: walk.RGB(0xF7, 0xF8, 0xFA), navBg: walk.RGB(0xFF, 0xFF, 0xFF), cardBg: walk.RGB(0xFF, 0xFF, 0xFF),
		accent: walk.RGB(0x1E, 0x6F, 0x50), text: walk.RGB(0x1A, 0x1A, 0x1A), muted: walk.RGB(0x5F, 0x5F, 0x5F), line: walk.RGB(0xDD, 0xE1, 0xE6),
	},
	{
		id: "classico", label: "Classico (schede)", nav: "tabs", cards: false,
	},
}

func themeByID(id string) *theme {
	for _, t := range themes {
		if t.id == id {
			return t
		}
	}
	return themes[0]
}

// Palette del marchio Rondo (rondochat.com).
var (
	rondoNotte   = walk.RGB(0x03, 0x15, 0x2B)
	rondoVerde   = walk.RGB(0x10, 0xBE, 0x8C)
	rondoBosco   = walk.RGB(0x00, 0x66, 0x4A)
	rondoMenta   = walk.RGB(0xE2, 0xF6, 0xED)
	rondoTesto   = walk.RGB(0x3A, 0x4B, 0x5E)
	rondoBianco  = walk.RGB(0xFF, 0xFF, 0xFF)
	rondoGiallo  = walk.RGB(0xFF, 0xD2, 0x4A)
	rondoCorallo = walk.RGB(0xFF, 0x8B, 0x6B)
	rondoLilla   = walk.RGB(0xCB, 0xB8, 0xFF)
)

// Simboli del carattere "Segoe MDL2 Assets" (Windows 10 e 11).
const (
	glyphHome     = '\uE80F'
	glyphJobs     = '\uE823'
	glyphRestore  = '\uE777'
	glyphLock     = '\uE72E'
	glyphCloud    = '\uE753'
	glyphMail     = '\uE715'
	glyphSettings = '\uE713'
	glyphLog      = '\uE8A5'
	glyphHelp     = '\uE897'
)

// card raccoglie dei controlli sotto un titolo: riquadro bianco negli stili
// moderni, cornice (GroupBox) nello stile classico. assign riceve il contenitore
// esterno, da usare per mostrarlo o nasconderlo.
func (u *ui) card(title string, assign **walk.Composite, visible bool, stretch int, children ...Widget) Widget {
	if !u.th.cards {
		return Composite{
			AssignTo: assign, Visible: visible, StretchFactor: stretch,
			Layout: VBox{MarginsZero: true},
			Children: []Widget{
				GroupBox{Title: title, Layout: VBox{}, Children: children},
			},
		}
	}
	if u.th.ident {
		all := []Widget{}
		if title != "" {
			all = append(all, u.titled(Label{Text: title, Font: Font{Family: fontBody, PointSize: 14, Bold: true}, TextColor: u.th.text}, title))
		}
		all = append(all, children...)
		return Composite{
			AssignTo: assign, Visible: visible, StretchFactor: stretch,
			Layout:   VBox{Margins: Margins{Top: 6, Bottom: 6}, Spacing: 8},
			Children: all,
		}
	}
	all := []Widget{}
	if title != "" {
		all = append(all, u.titled(Label{Text: title, Font: Font{Family: "Segoe UI Semibold", PointSize: 10}, TextColor: u.th.text}, title))
	}
	all = append(all, children...)
	return Composite{
		AssignTo: assign, Visible: visible, StretchFactor: stretch,
		Background: SolidColorBrush{Color: u.th.cardBg},
		Layout:     VBox{Margins: Margins{Left: 16, Top: 12, Right: 16, Bottom: 14}, Spacing: 8},
		Children:   all,
	}
}

// pageTitle è il titolo grande in cima alla pagina (non nello stile classico).
func (u *ui) pageTitle(text string) []Widget {
	if !u.th.cards {
		return nil
	}
	if u.th.ident {
		return []Widget{u.titled(Label{Text: text, Font: Font{Family: fontHeavy, PointSize: 24}, TextColor: u.th.text, MinSize: Size{Height: 48}}, text)}
	}
	return []Widget{u.titled(Label{Text: text, Font: Font{Family: "Segoe UI Semibold", PointSize: 18}, TextColor: u.th.text, MinSize: Size{Height: 40}}, text)}
}

// navBar è il menu disegnato a mano: verticale (stile moderno) o orizzontale
// con icone sopra il nome (stile barra). I controlli standard di Windows non
// mostrano bene la voce selezionata, per questo è disegnato qui.
type navBar struct {
	cw       *walk.CustomWidget
	th       *theme
	vertical bool
	items    []*section
	sel      int
	onSelect func(int)

	font, fontSel, glyph *walk.Font
	dpi                  int
}

const (
	navItemH96 = 40  // altezza voce, menu verticale
	navTopW96  = 112 // larghezza voce, barra orizzontale
	navTopH96  = 66  // altezza barra orizzontale
)

func (u *ui) navWidget(nb *navBar) Widget {
	nb.font, _ = walk.NewFont("Segoe UI", 10, 0)
	nb.fontSel, _ = walk.NewFont("Segoe UI Semibold", 10, 0)
	if nb.th.ident {
		nb.font, _ = walk.NewFont(fontBody, 11, 0)
		nb.fontSel, _ = walk.NewFont(fontBody, 11, walk.FontBold)
	}
	gsize := 12
	if !nb.vertical {
		nb.font, _ = walk.NewFont("Segoe UI", 9, 0)
		nb.fontSel, _ = walk.NewFont("Segoe UI Semibold", 9, 0)
		gsize = 16
	}
	nb.glyph, _ = walk.NewFont("Segoe MDL2 Assets", gsize, 0)
	cw := CustomWidget{
		AssignTo:            &nb.cw,
		PaintPixels:         nb.paint,
		InvalidatesOnResize: true,
		ClearsBackground:    true,
		OnMouseDown: func(x, y int, b walk.MouseButton) {
			if b != walk.LeftButton {
				return
			}
			if i := nb.hit(x, y); i >= 0 && i != nb.sel {
				nb.sel = i
				_ = nb.cw.Invalidate()
				nb.onSelect(i)
			}
		},
	}
	if nb.vertical {
		cw.MinSize = Size{Width: 212, Height: 100}
		cw.MaxSize = Size{Width: 212, Height: 100000}
	} else {
		cw.MinSize = Size{Width: 300, Height: navTopH96}
		cw.MaxSize = Size{Width: 100000, Height: navTopH96}
	}
	return cw
}

func (nb *navBar) px(v int) int {
	if nb.dpi == 0 {
		nb.dpi = int(win.GetDpiForWindow(nb.cw.Handle()))
		if nb.dpi == 0 {
			nb.dpi = 96
		}
	}
	return walk.IntFrom96DPI(v, nb.dpi)
}

func (nb *navBar) itemRect(i int) walk.Rectangle {
	if nb.vertical {
		return walk.Rectangle{X: nb.px(8), Y: nb.px(8) + i*nb.px(navItemH96), Width: nb.cw.ClientBoundsPixels().Width - nb.px(16), Height: nb.px(navItemH96 - 4)}
	}
	return walk.Rectangle{X: nb.px(8) + i*nb.px(navTopW96), Y: 0, Width: nb.px(navTopW96), Height: nb.px(navTopH96)}
}

func (nb *navBar) hit(x, y int) int {
	for i := range nb.items {
		r := nb.itemRect(i)
		if x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height {
			return i
		}
	}
	return -1
}

func (nb *navBar) select_(i int) {
	if i != nb.sel {
		nb.sel = i
		if nb.cw != nil {
			_ = nb.cw.Invalidate()
		}
	}
}

func (nb *navBar) paint(c *walk.Canvas, _ walk.Rectangle) error {
	nb.dpi = c.DPI()
	b := nb.cw.ClientBoundsPixels()
	smooth := nb.th.ident && nb.vertical
	if smooth {
		// Fondo e pillola con i bordi smussati.
		g := newAA(b.Width, b.Height, nb.th.navBg)
		if nb.sel >= 0 && nb.sel < len(nb.items) {
			r := nb.itemRect(nb.sel)
			g.roundRect(nb.th.cardBg, float64(r.X), float64(r.Y), float64(r.Width), float64(r.Height), float64(r.Height)/2)
		}
		g.blit(c, 0, 0)
	} else {
		bg, _ := walk.NewSolidColorBrush(nb.th.navBg)
		defer bg.Dispose()
		_ = c.FillRectanglePixels(bg, walk.Rectangle{Width: b.Width, Height: b.Height})
	}
	sel, _ := walk.NewSolidColorBrush(nb.th.cardBg)
	defer sel.Dispose()
	acc, _ := walk.NewSolidColorBrush(nb.th.accent)
	defer acc.Dispose()
	line, _ := walk.NewSolidColorBrush(nb.th.line)
	defer line.Dispose()

	if !nb.vertical {
		_ = c.FillRectanglePixels(line, walk.Rectangle{Y: b.Height - nb.px(1), Width: b.Width, Height: nb.px(1)})
	}
	for i, it := range nb.items {
		r := nb.itemRect(i)
		selected := i == nb.sel
		font, color := nb.font, nb.th.text
		if nb.th.ident {
			color = nb.th.navMuted
			if selected {
				color = nb.th.navText
			}
		}
		if selected {
			font = nb.fontSel
		}
		if nb.vertical {
			if selected && nb.th.ident {
				// Pillola verde (già disegnata) con testo notte, come i bottoni del sito.
				color = nb.th.navBg
			} else if selected {
				_ = c.FillRoundedRectanglePixels(sel, r, walk.Size{Width: nb.px(8), Height: nb.px(8)})
				_ = c.FillRoundedRectanglePixels(acc, walk.Rectangle{X: r.X + nb.px(2), Y: r.Y + r.Height/2 - nb.px(8), Width: nb.px(3), Height: nb.px(16)}, walk.Size{Width: nb.px(3), Height: nb.px(3)})
			}
			gc := nb.th.muted
			if nb.th.ident {
				gc = nb.th.navMuted
			}
			if selected {
				gc = nb.th.accent
				if nb.th.ident {
					gc = nb.th.navBg
				}
			}
			_ = c.DrawTextPixels(string(it.glyph), nb.glyph, gc, walk.Rectangle{X: r.X + nb.px(14), Y: r.Y, Width: nb.px(24), Height: r.Height}, walk.TextSingleLine|walk.TextVCenter|walk.TextCenter)
			_ = c.DrawTextPixels(it.title, font, color, walk.Rectangle{X: r.X + nb.px(48), Y: r.Y, Width: r.Width - nb.px(52), Height: r.Height}, walk.TextSingleLine|walk.TextVCenter|walk.TextEndEllipsis)
			continue
		}
		gc := nb.th.muted
		if selected {
			gc = nb.th.accent
			color = nb.th.accent
			_ = c.FillRectanglePixels(acc, walk.Rectangle{X: r.X + nb.px(12), Y: r.Y + r.Height - nb.px(3), Width: r.Width - nb.px(24), Height: nb.px(3)})
		}
		_ = c.DrawTextPixels(string(it.glyph), nb.glyph, gc, walk.Rectangle{X: r.X, Y: r.Y + nb.px(10), Width: r.Width, Height: nb.px(26)}, walk.TextSingleLine|walk.TextVCenter|walk.TextCenter)
		_ = c.DrawTextPixels(it.title, font, color, walk.Rectangle{X: r.X + nb.px(2), Y: r.Y + nb.px(38), Width: r.Width - nb.px(4), Height: nb.px(20)}, walk.TextSingleLine|walk.TextVCenter|walk.TextCenter|walk.TextEndEllipsis)
	}
	return nil
}
