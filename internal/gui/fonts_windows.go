//go:build windows

package gui

import (
	"bytes"
	_ "embed"
	"image/png"
	"syscall"
	"unsafe"

	"github.com/tailscale/walk"
)

// Gabarito è il carattere del marchio Rondo (rondochat.com), con licenza SIL
// Open Font License (assets/OFL-Gabarito.txt). Viene caricato solo per questo
// processo, senza installarlo nel sistema.
var (
	//go:embed assets/Gabarito-Regular.ttf
	fontRegular []byte
	//go:embed assets/Gabarito-Bold.ttf
	fontBold []byte
	//go:embed assets/Gabarito-Black.ttf
	fontBlack []byte
	//go:embed assets/rondo-logo.png
	logoPNG []byte
)

// Nomi dei caratteri come li vede Windows.
const (
	fontBody  = "Gabarito"       // normale e grassetto
	fontHeavy = "Gabarito Black" // titoli grandi
)

var procAddFontMemResourceEx = syscall.NewLazyDLL("gdi32.dll").NewProc("AddFontMemResourceEx")

func loadBrandFonts() {
	for _, f := range [][]byte{fontRegular, fontBold, fontBlack} {
		var n uint32
		_, _, _ = procAddFontMemResourceEx.Call(uintptr(unsafe.Pointer(&f[0])), uintptr(len(f)), 0, uintptr(unsafe.Pointer(&n)))
	}
}

// logoBitmap restituisce il logo Rondo come immagine per la finestra.
func logoBitmap() (*walk.Bitmap, *walk.Icon) {
	img, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return nil, nil
	}
	bmp, _ := walk.NewBitmapFromImageForDPI(img, 96)
	ic, _ := walk.NewIconFromImage(img)
	return bmp, ic
}
