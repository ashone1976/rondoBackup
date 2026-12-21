//go:build windows

package platform

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                         = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procShutdownBlockReasonCreate  = user32.NewProc("ShutdownBlockReasonCreate")
	procShutdownBlockReasonDestroy = user32.NewProc("ShutdownBlockReasonDestroy")
	kernel32                       = windows.NewLazySystemDLL("kernel32.dll")
	procSetProcessShutdownParams   = kernel32.NewProc("SetProcessShutdownParameters")
)

const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type msg struct {
	Hwnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// OnShutdown registra una funzione da eseguire quando Windows si spegne, si
// riavvia o l'utente esce. Windows attende (mostrando reason) finché fn non
// termina, così l'unità cifrata può caricare le modifiche e smontarsi.
func OnShutdown(reason string, fn func()) {
	go func() {
		runtime.LockOSThread()
		// Chiede di essere avvisati tra i primi alla chiusura della sessione.
		procSetProcessShutdownParams.Call(0x3FF, 0)
		var hwnd windows.HWND
		done := false
		wndProc := syscall.NewCallback(func(h windows.HWND, m uint32, w, l uintptr) uintptr {
			switch m {
			case wmQueryEndSession:
				if !done {
					r, _ := windows.UTF16PtrFromString(reason)
					procShutdownBlockReasonCreate.Call(uintptr(h), uintptr(unsafe.Pointer(r)))
					fn()
					done = true
					procShutdownBlockReasonDestroy.Call(uintptr(h))
				}
				return 1
			case wmEndSession:
				return 0
			}
			ret, _, _ := procDefWindowProcW.Call(uintptr(h), uintptr(m), w, l)
			return ret
		})
		cls, _ := windows.UTF16PtrFromString("RondoBackupShutdownWatcher")
		wc := wndClassEx{WndProc: wndProc, ClassName: cls}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			return
		}
		// Finestra top-level invisibile (non message-only: queste non ricevono
		// WM_QUERYENDSESSION).
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)),
			0, 0, 0, 0, 0, 0, 0, 0, 0)
		if h == 0 {
			return
		}
		hwnd = windows.HWND(h)
		_ = hwnd
		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
}
