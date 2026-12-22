//go:build windows

package gui

import (
	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
)

// pill è un bottone a pillola come quelli di rondochat.com (notte su verde),
// disegnato a mano perché i bottoni di Windows non si possono arrotondare.
type pill struct {
	cw       *walk.CustomWidget
	text     string
	enabled  bool
	onClick  func()
	font     *walk.Font
	fg, bg   walk.Color
	outlined bool
	// surface è il colore dietro la pillola (verde nella finestra del codice).
	surface walk.Color
	height  int
}

func (p *pill) widget(minW int) Widget {
	p.enabled = true
	if p.height == 0 {
		p.height = 46
	}
	if p.surface == 0 {
		p.surface = rondoVerde
	}
	size := 11
	if p.height < 40 {
		size = 10
	}
	p.font, _ = walk.NewFont(fontBody, size, walk.FontBold)
	return Composite{
		MinSize: Size{Width: minW, Height: p.height},
		MaxSize: Size{Width: minW, Height: p.height},
		Layout:  HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			MinSize:             Size{Width: minW, Height: p.height},
			MaxSize:             Size{Width: minW, Height: p.height},
			AssignTo:            &p.cw,
			PaintPixels:         p.paint,
			InvalidatesOnResize: true,
			ClearsBackground:    true,
			OnMouseUp: func(x, y int, b walk.MouseButton) {
				if b == walk.LeftButton && p.enabled && p.onClick != nil {
					p.onClick()
				}
			},
		}},
	}
}

func (p *pill) setEnabled(on bool) {
	p.enabled = on
	if p.cw != nil && !p.cw.IsDisposed() {
		_ = p.cw.Invalidate()
	}
}

func (p *pill) paint(c *walk.Canvas, _ walk.Rectangle) error {
	b := p.cw.ClientBoundsPixels()
	g := newAA(b.Width, b.Height, p.surface)
	// Se Windows dà al controllo più altezza del previsto, la pillola resta
	// della sua altezza, centrata.
	h := float64(min(b.Height, walk.IntFrom96DPI(p.height, c.DPI())))
	y := (float64(b.Height) - h) / 2
	w := float64(b.Width)
	fg := p.fg
	if p.outlined {
		if !p.enabled {
			fg = walk.RGB(0xA9, 0xB6, 0xC6)
		}
		g.roundRectOutline(fg, p.surface, 0.5, y+0.5, w-1, h-1, h/2, float64(walk.IntFrom96DPI(2, c.DPI())))
	} else {
		bg := p.bg
		if !p.enabled {
			bg = walk.RGB(0xA9, 0xB6, 0xC6)
		}
		g.roundRect(bg, 0, y, w, h, h/2)
	}
	g.blit(c, 0, 0)
	_ = c.DrawTextPixels(p.text, p.font, fg, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}

func mustBrush(c walk.Color) walk.Brush {
	b, _ := walk.NewSolidColorBrush(c)
	return b
}

// btn è un bottone della pagina: pillola nello stile Rondo, bottone di
// Windows negli altri stili.
type btn struct {
	pb *walk.PushButton
	p  *pill
}

func (b *btn) setEnabled(on bool) {
	if b.p != nil {
		b.p.setEnabled(on)
	} else if b.pb != nil {
		b.pb.SetEnabled(on)
	}
}

// button crea un bottone; primary è il bottone principale della pagina.
func (u *ui) button(text string, primary bool, onClick func()) (Widget, *btn) {
	b := &btn{}
	if !u.th.ident {
		return PushButton{AssignTo: &b.pb, Text: text, OnClicked: onClick}, b
	}
	b.p = &pill{text: text, onClick: onClick, surface: u.th.bg, height: 36}
	if primary {
		b.p.fg, b.p.bg = rondoBianco, rondoNotte
	} else {
		b.p.fg, b.p.outlined = rondoNotte, true
	}
	w := 36 + 8*len([]rune(text))
	return b.p.widget(w), b
}
