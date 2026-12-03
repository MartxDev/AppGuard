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

// Diálogos de archivo nativos (comdlg32).
var (
	comdlg32         = windows.NewLazySystemDLL("comdlg32.dll")
	procGetSaveName  = comdlg32.NewProc("GetSaveFileNameW")
	procGetOpenName  = comdlg32.NewProc("GetOpenFileNameW")
	procCommDlgError = comdlg32.NewProc("CommDlgExtendedError")
)

type openFileName struct {
	structSize    uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	customFilter  *uint16
	maxCustFilter uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	fileExtension uint16
	defExt        *uint16
	custData      uintptr
	hook          uintptr
	templateName  *uint16
	reserved      uintptr
	reservedDw    uint32
	flagsEx       uint32
}

const (
	ofnOverwritePrompt = 0x00000002
	ofnHideReadOnly    = 0x00000004
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
)

// errCancelled indica que se cerró el diálogo sin elegir archivo.
var errCancelled = fmt.Errorf("cancelado")

// fileDialog abre el diálogo de guardar (save) o abrir archivos JSON y
// devuelve la ruta elegida o errCancelled.
func fileDialog(owner uintptr, save bool, title, defName string) (string, error) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	copy(buf, windows.StringToUTF16(defName))
	filter := windows.StringToUTF16("Configuración de AppGuard (*.json)\x00*.json\x00Todos los archivos\x00*.*\x00")
	ofn := openFileName{
		owner:   owner,
		filter:  &filter[0],
		file:    &buf[0],
		maxFile: uint32(len(buf)),
		title:   windows.StringToUTF16Ptr(title),
		defExt:  windows.StringToUTF16Ptr("json"),
		flags:   ofnExplorer | ofnNoChangeDir | ofnHideReadOnly | ofnPathMustExist,
	}
	ofn.structSize = uint32(unsafe.Sizeof(ofn))
	proc := procGetOpenName
	if save {
		proc = procGetSaveName
		ofn.flags |= ofnOverwritePrompt
	} else {
		ofn.flags |= ofnFileMustExist
	}
	if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&ofn))); r == 0 {
		if code, _, _ := procCommDlgError.Call(); code != 0 {
			return "", fmt.Errorf("error del diálogo de archivos (%#x)", code)
		}
		return "", errCancelled
	}
	return windows.UTF16ToString(buf), nil
}
