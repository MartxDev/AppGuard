//go:build windows

package gui

import (
	"fmt"
	"strings"
	"unsafe"

	"gioui.org/app"
	"gioui.org/io/event"
	"golang.org/x/sys/windows"
)

var (
	dwmapi            = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	user32            = windows.NewLazySystemDLL("user32.dll")
	procFindWindow    = user32.NewProc("FindWindowW")
	procShowWindow    = user32.NewProc("ShowWindow")
	procIsIconic      = user32.NewProc("IsIconic")
	procSetForeground = user32.NewProc("SetForegroundWindow")
)

const (
	dwmwaUseImmersiveDarkMode = 20
	dwmwaBorderColor          = 34
	dwmwaCaptionColor         = 35
	dwmwaTextColor            = 36
	dwmwaWindowCornerPref     = 33
	dwmwcpRound               = 2
	swRestore                 = 9
)

func viewHandle(e event.Event) (uintptr, bool) {
	if v, ok := e.(app.Win32ViewEvent); ok {
		return v.HWND, true
	}
	return 0, false
}

func colorRef(r, g, b uint8) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

// styleWindow pone la barra de título nativa a juego con el tema oscuro
// (Windows 11; en Windows 10 solo aplica el modo oscuro, el resto se ignora).
func styleWindow(hwnd uintptr) {
	if procDwmSetAttr.Find() != nil {
		return
	}
	set := func(attr uint32, v uint32) {
		_, _, _ = procDwmSetAttr.Call(hwnd, uintptr(attr), uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v))
	}
	set(dwmwaUseImmersiveDarkMode, 1)
	set(dwmwaCaptionColor, colorRef(colChrome.R, colChrome.G, colChrome.B))
	set(dwmwaTextColor, colorRef(colText.R, colText.G, colText.B))
	set(dwmwaBorderColor, colorRef(colBorder.R, colBorder.G, colBorder.B))
	set(dwmwaWindowCornerPref, dwmwcpRound) // esquinas redondeadas (Windows 11)
}

// FocusExisting trae al frente una ventana de AppGuard ya abierta. Devuelve
// true si la había (y entonces esta instancia no debe abrir otra).
func FocusExisting() bool {
	cls, _ := windows.UTF16PtrFromString(WindowClass)
	h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(cls)), 0)
	if h == 0 {
		return false
	}
	if r, _, _ := procIsIconic.Call(h); r != 0 {
		_, _, _ = procShowWindow.Call(h, swRestore)
	}
	_, _, _ = procSetForeground.Call(h)
	return true
}

// openURL abre una dirección https en el navegador predeterminado.
func openURL(url string) error {
	if !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("dirección no válida: %s", url)
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(url), nil, nil, windows.SW_SHOWNORMAL)
}
