//go:build windows

package tray

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW        = user32.NewProc("RegisterClassExW")
	procCreateWindowExW         = user32.NewProc("CreateWindowExW")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procDefWindowProcW          = user32.NewProc("DefWindowProcW")
	procGetMessageW             = user32.NewProc("GetMessageW")
	procPeekMessageW            = user32.NewProc("PeekMessageW")
	procTranslateMessage        = user32.NewProc("TranslateMessage")
	procDispatchMessageW        = user32.NewProc("DispatchMessageW")
	procPostMessageW            = user32.NewProc("PostMessageW")
	procPostQuitMessage         = user32.NewProc("PostQuitMessage")
	procRegisterWindowMessageW  = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu         = user32.NewProc("CreatePopupMenu")
	procAppendMenuW             = user32.NewProc("AppendMenuW")
	procTrackPopupMenu          = user32.NewProc("TrackPopupMenu")
	procDestroyMenu             = user32.NewProc("DestroyMenu")
	procSetForegroundWindow     = user32.NewProc("SetForegroundWindow")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procLoadImageW              = user32.NewProc("LoadImageW")
	procGetSystemMetrics        = user32.NewProc("GetSystemMetrics")
	procSetMenuDefaultItem      = user32.NewProc("SetMenuDefaultItem")
	procShellNotifyIconW        = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW        = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW            = kernel32.NewProc("CreateMutexW")
	procWTSGetActiveConsoleSess = kernel32.NewProc("WTSGetActiveConsoleSessionId")
)

const (
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmEndSession     = 0x0016
	wmCommand        = 0x0111
	wmContextMenu    = 0x007B
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmUser           = 0x0400
	pmRemove         = 0x0001
	wmApp            = 0x8000
	ninSelect        = wmUser + 0
	ninKeySelect     = wmUser + 1
	ninBalloonShow   = wmUser + 2
	ninBalloonHide   = wmUser + 3
	ninBalloonTime   = wmUser + 4
	ninBalloonClick  = wmUser + 5
	nimAdd           = 0
	nimModify        = 1
	nimDelete        = 2
	nimSetVersion    = 4
	nifMessage       = 0x01
	nifIcon          = 0x02
	nifTip           = 0x04
	nifInfo          = 0x10
	nifShowTip       = 0x80
	niifUser         = 0x04
	niifNoSound      = 0x10
	niifLargeIcon    = 0x20
	niifRespectQuiet = 0x80
	notifyVersion4   = 4
	mfString         = 0x0000
	mfSeparator      = 0x0800
	mfGrayed         = 0x0001
	tpmRightButton   = 0x0002
	tpmReturnCmd     = 0x0100
	tpmBottomAlign   = 0x0020
	imageIcon        = 1
	smCxIcon         = 11
	smCxSmIcon       = 49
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

type point struct{ X, Y int32 }

type msg struct {
	HWnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	private uint32
}

// notifyIconData es NOTIFYICONDATAW (versión completa, Vista o posterior).
type notifyIconData struct {
	Size            uint32
	HWnd            windows.HWND
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            windows.Handle
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32 // unión con uTimeout
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        windows.GUID
	BalloonIcon     windows.Handle
}

func copyUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		u = []uint16{0}
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func shellNotify(op uint32, d *notifyIconData) error {
	d.Size = uint32(unsafe.Sizeof(*d))
	r, _, err := procShellNotifyIconW.Call(uintptr(op), uintptr(unsafe.Pointer(d)))
	if r == 0 {
		if err == nil || errors.Is(err, windows.ERROR_SUCCESS) {
			err = errors.New("Shell_NotifyIcon falló")
		}
		return err
	}
	return nil
}

func moduleHandle() windows.Handle {
	h, _, _ := procGetModuleHandleW.Call(0)
	return windows.Handle(h)
}

// loadAppIcon carga el icono 1 del ejecutable al tamaño del sistema indicado.
func loadAppIcon(metric int) windows.Handle {
	sz, _, _ := procGetSystemMetrics.Call(uintptr(metric))
	if sz == 0 {
		sz = 16
	}
	h, _, _ := procLoadImageW.Call(uintptr(moduleHandle()), 1, imageIcon, sz, sz, 0)
	if h == 0 {
		// IDI_APPLICATION como reserva (exe sin recursos, p. ej. en desarrollo).
		h, _, _ = procLoadImageW.Call(0, 32512, imageIcon, sz, sz, 0x8000 /*LR_SHARED*/)
	}
	return windows.Handle(h)
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}
