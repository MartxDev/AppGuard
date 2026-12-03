//go:build windows

package gui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/config"
	"appguard/internal/winutil"
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	procSHDefExtractIcn = shell32.NewProc("SHDefExtractIconW")
	procDestroyIcon     = user32.NewProc("DestroyIcon")
	procGetIconInfo     = user32.NewProc("GetIconInfo")
	procGetDC           = user32.NewProc("GetDC")
	procReleaseDC       = user32.NewProc("ReleaseDC")
	procGetDIBits       = gdi32.NewProc("GetDIBits")
	procDeleteObject    = gdi32.NewProc("DeleteObject")
)

// extractTargetIcon busca el icono de una app vigilada: primero el que
// declara en "Programas instalados" y después el de su ejecutable principal.
func extractTargetIcon(t config.Target, size int) image.Image {
	for _, c := range iconCandidates(t) {
		file, idx := splitIconRef(c)
		if file == "" {
			continue
		}
		if img := extractIcon(file, idx, size); img != nil {
			return img
		}
	}
	return nil
}

func iconCandidates(t config.Target) []string {
	var out []string
	var dirs []string
	for _, u := range t.Uninstall {
		if u.Key != "" {
			if k, err := winutil.OpenRead(u.Key); err == nil {
				if v := winutil.ExpandEnv(winutil.ReadString(k, "DisplayIcon")); v != "" {
					out = append(out, v)
				}
				if v := winutil.ExpandEnv(winutil.ReadString(k, "InstallLocation")); v != "" {
					dirs = append(dirs, v)
				}
				k.Close()
			}
		}
		// Windows Installer: el icono del producto se guarda aparte.
		if code := u.ProductCode; code != "" || u.WindowsInstaller {
			if code == "" {
				code = u.Key[strings.LastIndexByte(u.Key, '\\')+1:]
			}
			if packed := packGUID(code); packed != "" {
				if k, err := winutil.OpenRead(`HKLM\SOFTWARE\Classes\Installer\Products\` + packed); err == nil {
					if v := winutil.ExpandEnv(winutil.ReadString(k, "ProductIcon")); v != "" {
						out = append(out, v)
					}
					k.Close()
				}
			}
		}
		if u.InstallLocation != "" {
			dirs = append(dirs, winutil.ExpandEnv(u.InstallLocation))
		}
	}
	for _, d := range t.InstallDirs {
		dirs = append(dirs, winutil.ExpandEnv(d))
	}
	var names []string
	for _, r := range t.ProcessRules {
		if r.Path != "" && !strings.ContainsAny(r.Path, "*?") && strings.EqualFold(filepath.Ext(r.Path), ".exe") {
			out = append(out, winutil.ExpandEnv(r.Path))
		}
		if r.Name != "" && !strings.ContainsAny(r.Name, "*?") {
			names = append(names, strings.ToLower(r.Name))
		}
	}
	for _, d := range dirs {
		if e := mainExe(d, names); e != "" {
			out = append(out, e)
		}
	}
	// Último recurso: el ejecutable que la desinstala, si es el de la propia
	// app (rustdesk.exe --uninstall) y no un desinstalador genérico.
	for _, u := range t.Uninstall {
		if e := commandExe(u.UninstallString); e != "" {
			n := strings.ToLower(filepath.Base(e))
			if n != "msiexec.exe" && !strings.HasPrefix(n, "unins") && !strings.Contains(n, "uninst") &&
				!strings.Contains(n, "setup") && !strings.Contains(n, "install") && n != "update.exe" {
				out = append(out, e)
			}
		}
	}
	return out
}

// commandExe saca el ejecutable de una línea de comandos.
func commandExe(cmd string) string {
	cmd = strings.TrimSpace(winutil.ExpandEnv(cmd))
	if strings.HasPrefix(cmd, `"`) {
		if i := strings.IndexByte(cmd[1:], '"'); i > 0 {
			return cmd[1 : i+1]
		}
		return ""
	}
	if i := strings.Index(strings.ToLower(cmd), ".exe"); i > 0 {
		return cmd[:i+4]
	}
	return ""
}

// packGUID convierte {12345678-ABCD-...} al formato "empaquetado" con que
// Windows Installer nombra sus claves.
func packGUID(g string) string {
	g = strings.Trim(strings.TrimSpace(g), "{}")
	p := strings.Split(g, "-")
	if len(p) != 5 || len(p[0]) != 8 || len(p[1]) != 4 || len(p[2]) != 4 || len(p[3]) != 4 || len(p[4]) != 12 {
		return ""
	}
	rev := func(s string) string {
		b := []byte(s)
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		return string(b)
	}
	swap := func(s string) string { // invierte cada pareja de dígitos
		b := []byte(s)
		for i := 0; i+1 < len(b); i += 2 {
			b[i], b[i+1] = b[i+1], b[i]
		}
		return string(b)
	}
	return strings.ToUpper(rev(p[0]) + rev(p[1]) + rev(p[2]) + swap(p[3]) + swap(p[4]))
}

// mainExe elige el ejecutable que representa a la app dentro de su carpeta:
// el que nombran sus reglas de procesos o, si no, el más grande que no sea
// un desinstalador o un actualizador.
func mainExe(dir string, names []string) string {
	var best string
	var bestSize int64
	try := func(d string) {
		ents, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range ents {
			n := strings.ToLower(e.Name())
			if e.IsDir() || !strings.HasSuffix(n, ".exe") {
				continue
			}
			for _, w := range names {
				if n == w {
					best, bestSize = filepath.Join(d, e.Name()), 1<<62
					return
				}
			}
			if strings.HasPrefix(n, "unins") || strings.Contains(n, "uninstall") || strings.Contains(n, "update") ||
				strings.Contains(n, "crash") || strings.Contains(n, "helper") || strings.Contains(n, "setup") {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Size() > bestSize {
				best, bestSize = filepath.Join(d, e.Name()), fi.Size()
			}
		}
	}
	try(dir)
	if best == "" {
		// Apps que dejan el ejecutable en una subcarpeta (bin, app-1.2.3…).
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if e.IsDir() {
					try(filepath.Join(dir, e.Name()))
				}
			}
		}
	}
	return best
}

// splitIconRef separa "C:\ruta\app.exe,3" (formato de DisplayIcon).
func splitIconRef(s string) (string, int) {
	s = strings.TrimSpace(s)
	idx := 0
	if i := strings.LastIndexByte(s, ','); i > 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(s[i+1:])); err == nil {
			idx, s = n, s[:i]
		}
	}
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "" {
		return "", 0
	}
	ext := strings.ToLower(filepath.Ext(s))
	if ext != ".exe" && ext != ".ico" && ext != ".dll" {
		return "", 0
	}
	if _, err := os.Stat(s); err != nil {
		return "", 0
	}
	return s, idx
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// extractIcon saca el icono idx del archivo al tamaño pedido (o el más
// cercano que tenga) como imagen RGBA.
func extractIcon(file string, idx, size int) image.Image {
	p, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return nil
	}
	var hicon windows.Handle
	r, _, _ := procSHDefExtractIcn.Call(uintptr(unsafe.Pointer(p)), uintptr(int32(idx)), 0,
		uintptr(unsafe.Pointer(&hicon)), 0, uintptr(size&0xffff))
	if r != 0 || hicon == 0 { // S_OK = 0
		return nil
	}
	defer procDestroyIcon.Call(uintptr(hicon))

	var ii iconInfo
	if ok, _, _ := procGetIconInfo.Call(uintptr(hicon), uintptr(unsafe.Pointer(&ii))); ok == 0 {
		return nil
	}
	if ii.hbmMask != 0 {
		defer procDeleteObject.Call(uintptr(ii.hbmMask))
	}
	if ii.hbmColor == 0 {
		return nil // icono monocromo: no merece la pena
	}
	defer procDeleteObject.Call(uintptr(ii.hbmColor))

	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, hdc)

	read := func(bmp windows.Handle) ([]byte, int, int) {
		// Primero se piden las dimensiones.
		var bi struct {
			h   bitmapInfoHeader
			pal [256]uint32
		}
		bi.h.Size = uint32(unsafe.Sizeof(bi.h))
		if r, _, _ := procGetDIBits.Call(hdc, uintptr(bmp), 0, 0, 0, uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
			return nil, 0, 0
		}
		w, h := int(bi.h.Width), int(bi.h.Height)
		if h < 0 {
			h = -h
		}
		if w <= 0 || h <= 0 || w > 512 || h > 512 {
			return nil, 0, 0
		}
		bi.h = bitmapInfoHeader{Size: bi.h.Size, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
		buf := make([]byte, w*h*4)
		if r, _, _ := procGetDIBits.Call(hdc, uintptr(bmp), 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
			return nil, 0, 0
		}
		return buf, w, h
	}
	px, w, h := read(ii.hbmColor)
	if px == nil {
		return nil
	}
	hasAlpha := false
	for i := 3; i < len(px); i += 4 {
		if px[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha && ii.hbmMask != 0 {
		if m, mw, mh := read(ii.hbmMask); m != nil && mw == w && mh >= h {
			mask = m
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			a := px[i+3]
			if !hasAlpha {
				a = 0xff
				if mask != nil && mask[i] != 0 { // en la máscara, blanco = transparente
					a = 0
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: px[i+2], G: px[i+1], B: px[i], A: a})
		}
	}
	return img
}
