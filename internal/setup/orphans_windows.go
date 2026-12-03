//go:build windows

package setup

import (
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/proc"
)

// Hasta la 0.3.0, al cerrar la ventana de AppGuard el proceso seguía vivo
// en segundo plano (Gio no devuelve el control del hilo principal). Esas
// copias huérfanas se cierran al abrir la interfaz o al actualizar.

// UIWindowClass es la clase de la ventana de la interfaz (gui.WindowClass).
const UIWindowClass = "AppGuard.GUI"

var (
	user32Orphans          = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows        = user32Orphans.NewProc("EnumWindows")
	procGetClassNameW      = user32Orphans.NewProc("GetClassNameW")
	procGetWindowThreadPID = user32Orphans.NewProc("GetWindowThreadProcessId")
)

// windowOwners devuelve los PID que tienen una ventana de la interfaz.
func windowOwners() map[uint32]bool {
	owners := map[uint32]bool{}
	buf := make([]uint16, 64)
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 && windows.UTF16ToString(buf[:n]) == UIWindowClass {
			var pid uint32
			procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			owners[pid] = true
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return owners
}

// isUICmdline indica si la línea de comandos abre la interfaz.
func isUICmdline(cmdline string) bool {
	args, err := windows.DecomposeCommandLine(cmdline)
	if err != nil || len(args) == 0 {
		return false
	}
	args = args[1:]
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return true
	}
	quiet := false
	for _, a := range args[1:] {
		switch strings.ToLower(a) {
		case "--quiet", "/quiet", "-q":
			quiet = true
		}
	}
	switch strings.ToLower(args[0]) {
	case "ui":
		return true
	case "setup", "uninstall-app":
		return !quiet
	}
	return false
}

// StopOrphanUIs cierra las copias de la interfaz que siguen vivas sin
// ventana. Deja en paz las recién lanzadas (pueden estar abriéndola) y las
// que no se pueden consultar. Devuelve cuántas cerró.
func StopOrphanUIs() int {
	all, err := proc.Snapshot()
	if err != nil {
		return 0
	}
	owners := windowOwners()
	me := uint32(os.Getpid())
	n := 0
	for _, p := range all {
		if p.PID == me || owners[p.PID] {
			continue
		}
		name := strings.ToLower(p.Name)
		if !strings.HasPrefix(name, "appguard") || !strings.HasSuffix(name, ".exe") {
			continue
		}
		cl := p.Cmdline()
		if cl == "" || !isUICmdline(cl) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, p.PID)
		if err != nil {
			continue
		}
		var created, exit, kern, user windows.Filetime
		if windows.GetProcessTimes(h, &created, &exit, &kern, &user) == nil &&
			time.Since(time.Unix(0, created.Nanoseconds())) > 30*time.Second {
			if windows.TerminateProcess(h, 0) == nil {
				_, _ = windows.WaitForSingleObject(h, 2000)
				n++
			}
		}
		windows.CloseHandle(h)
	}
	return n
}
