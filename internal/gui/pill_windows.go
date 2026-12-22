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
	back, _ := walk.NewSolidColorBrush(rondoVerde)
	defer back.Dispose()
	_ = c.FillRectanglePixels(back, walk.Rectangle{Width: b.Width, Height: b.Height})
	fg := p.fg
	if p.outlined {
		pen, err := walk.NewGeometricPen(walk.PenSolid|walk.PenInsideFrame, walk.IntFrom96DPI(2, c.DPI()), mustBrush(p.fg))
		if err == nil {
			_ = c.DrawRoundedRectanglePixels(pen, walk.Rectangle{X: 1, Y: 1, Width: b.Width - 2, Height: b.Height - 2}, walk.Size{Width: b.Height, Height: b.Height})
			pen.Dispose()
		}
	} else {
		bg := p.bg
		if !p.enabled {
			bg = rondoTesto
		}
		br, _ := walk.NewSolidColorBrush(bg)
		defer br.Dispose()
		_ = c.FillRoundedRectanglePixels(br, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.Size{Width: b.Height, Height: b.Height})
	}
	_ = c.DrawTextPixels(p.text, p.font, fg, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
	return nil
}

func mustBrush(c walk.Color) walk.Brush {
	b, _ := walk.NewSolidColorBrush(c)
	return b
}
