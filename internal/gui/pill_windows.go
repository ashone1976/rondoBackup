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
}

func (p *pill) widget(minW int) Widget {
	p.enabled = true
	p.font, _ = walk.NewFont(fontBody, 11, walk.FontBold)
	return Composite{
		MinSize: Size{Width: minW, Height: 46},
		MaxSize: Size{Width: minW, Height: 46},
		Layout:  HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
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
	g := newAA(b.Width, b.Height, rondoVerde)
	w, h := float64(b.Width), float64(b.Height)
	if p.outlined {
		g.roundRectOutline(p.fg, rondoVerde, 0.5, 0.5, w-1, h-1, h/2, float64(walk.IntFrom96DPI(2, c.DPI())))
	} else {
		bg := p.bg
		if !p.enabled {
			bg = rondoTesto
		}
		g.roundRect(bg, 0, 0, w, h, h/2)
	}
	g.blit(c, 0, 0)
	_ = c.DrawTextPixels(p.text, p.font, p.fg, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}

func mustBrush(c walk.Color) walk.Brush {
	b, _ := walk.NewSolidColorBrush(c)
	return b
}
