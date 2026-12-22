//go:build windows

package gui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// aa disegna forme con i bordi smussati (antialiasing) in un'immagine, che poi
// viene copiata sulla finestra. GDI disegna cerchi e pillole con i bordi a
// scaletta, ben visibili sugli schermi ad alta risoluzione.
type aa struct {
	img  *image.RGBA
	w, h int
}

func newAA(w, h int, bg walk.Color) *aa {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	a := &aa{img: image.NewRGBA(image.Rect(0, 0, w, h)), w: w, h: h}
	draw.Draw(a.img, a.img.Bounds(), image.NewUniform(rgba(bg)), image.Point{}, draw.Src)
	return a
}

func rgba(c walk.Color) color.RGBA {
	return color.RGBA{R: c.R(), G: c.G(), B: c.B(), A: 0xFF}
}

func (a *aa) fill(col walk.Color, path func(r *vector.Rasterizer)) {
	r := vector.NewRasterizer(a.w, a.h)
	path(r)
	r.Draw(a.img, a.img.Bounds(), image.NewUniform(rgba(col)), image.Point{})
}

// arc aggiunge al percorso un arco di cerchio come segmenti brevi.
func arc(r *vector.Rasterizer, cx, cy, rad, a0, a1 float64, first bool) {
	steps := int(math.Max(8, math.Abs(a1-a0)*rad/2))
	for i := 0; i <= steps; i++ {
		t := a0 + (a1-a0)*float64(i)/float64(steps)
		x, y := float32(cx+rad*math.Cos(t)), float32(cy+rad*math.Sin(t))
		if i == 0 && first {
			r.MoveTo(x, y)
		} else {
			r.LineTo(x, y)
		}
	}
}

func (a *aa) circle(col walk.Color, cx, cy, rad float64) {
	a.fill(col, func(r *vector.Rasterizer) {
		arc(r, cx, cy, rad, 0, 2*math.Pi, true)
		r.ClosePath()
	})
}

// sector riempie un pezzo di corona circolare tra gli angoli a0 e a1.
func (a *aa) sector(col walk.Color, cx, cy, r1, r2, a0, a1 float64) {
	a.fill(col, func(r *vector.Rasterizer) {
		arc(r, cx, cy, r2, a0, a1, true)
		arc(r, cx, cy, r1, a1, a0, false)
		r.ClosePath()
	})
}

// ring disegna un anello sottile (per i bordi dei tondi).
func (a *aa) ring(col walk.Color, cx, cy, rad, width float64) {
	a.sector(col, cx, cy, rad-width, rad, 0, 2*math.Pi)
}

// dashedRing disegna un anello tratteggiato, come il posto libero del sito.
func (a *aa) dashedRing(col walk.Color, cx, cy, rad, width float64, dashes int) {
	step := 2 * math.Pi / float64(dashes)
	for i := 0; i < dashes; i++ {
		a0 := float64(i) * step
		a.sector(col, cx, cy, rad-width, rad, a0, a0+step*0.55)
	}
}

// roundRect riempie un rettangolo con gli angoli arrotondati (pillola se
// rad è metà dell'altezza).
func (a *aa) roundRect(col walk.Color, x, y, w, h, rad float64) {
	rad = math.Min(rad, math.Min(w, h)/2)
	a.fill(col, func(r *vector.Rasterizer) {
		arc(r, x+w-rad, y+rad, rad, -math.Pi/2, 0, true)
		arc(r, x+w-rad, y+h-rad, rad, 0, math.Pi/2, false)
		arc(r, x+rad, y+h-rad, rad, math.Pi/2, math.Pi, false)
		arc(r, x+rad, y+rad, rad, math.Pi, 3*math.Pi/2, false)
		r.ClosePath()
	})
}

// roundRectOutline disegna solo il bordo di una pillola.
func (a *aa) roundRectOutline(col, inside walk.Color, x, y, w, h, rad, width float64) {
	a.roundRect(col, x, y, w, h, rad)
	a.roundRect(inside, x+width, y+width, w-2*width, h-2*width, rad-width)
}

// blit copia l'immagine sulla finestra in (x, y).
func (a *aa) blit(c *walk.Canvas, x, y int) {
	bmp, err := walk.NewBitmapFromImageForDPI(a.img, c.DPI())
	if err != nil {
		return
	}
	defer bmp.Dispose()
	_ = c.DrawImagePixels(bmp, walk.Point{X: x, Y: y})
}

// logoImage è il logo Rondo ridimensionato con un filtro di qualità alla
// dimensione esatta in pixel (la riduzione di Windows lo renderebbe seghettato).
var logoCache = map[int]*image.RGBA{}

func logoImage(size int) *image.RGBA {
	if img, ok := logoCache[size]; ok {
		return img
	}
	src, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	logoCache[size] = dst
	return dst
}

// logoWidget mostra il logo Rondo di size×size (a 96 dpi), nitido a ogni scala.
func logoWidget(size int, bg walk.Color) Widget {
	var cw *walk.CustomWidget
	return Composite{
		MinSize: Size{Width: size, Height: size},
		MaxSize: Size{Width: size, Height: size},
		Layout:  HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo: &cw, InvalidatesOnResize: true, ClearsBackground: true,
			MinSize: Size{Width: size, Height: size}, MaxSize: Size{Width: size, Height: size},
			PaintPixels: func(c *walk.Canvas, _ walk.Rectangle) error {
				b := cw.ClientBoundsPixels()
				s := b.Width
				if b.Height < s {
					s = b.Height
				}
				g := newAA(b.Width, b.Height, bg)
				if img := logoImage(s); img != nil {
					// Angoli arrotondati come l'icona del sito.
					mask := newAA(s, s, walk.RGB(0, 0, 0))
					mask.roundRect(walk.RGB(255, 255, 255), 0, 0, float64(s), float64(s), float64(s)*0.22)
					for y := 0; y < s; y++ {
						for x := 0; x < s; x++ {
							m := float64(mask.img.RGBAAt(x, y).R) / 255
							l, d := img.RGBAAt(x, y), g.img.RGBAAt(x, y)
							g.img.SetRGBA(x, y, color.RGBA{
								R: uint8(float64(l.R)*m + float64(d.R)*(1-m)),
								G: uint8(float64(l.G)*m + float64(d.G)*(1-m)),
								B: uint8(float64(l.B)*m + float64(d.B)*(1-m)), A: 0xFF,
							})
						}
					}
				}
				g.blit(c, 0, 0)
				return nil
			},
		}},
	}
}
