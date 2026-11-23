//go:build windows

// Package proc enumera procesos de forma barata (Toolhelp32), carga de forma
// perezosa la ruta, VersionInfo y línea de comandos, y finaliza árboles de
// procesos suspendiéndolos primero para que los "watchdogs" no reaccionen.
package proc

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/safety"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// Proc es un proceso en ejecución. Los campos caros se cargan al pedirlos.
type Proc struct {
	PID, PPID uint32
	Name      string

	pathOnce sync.Once
	path     string
	verOnce  sync.Once
	company  string
	product  string
	desc     string
	cmdOnce  sync.Once
	cmdline  string
	ctOnce   sync.Once
	created  int64
}

// ExeName devuelve el nombre del ejecutable.
func (p *Proc) ExeName() string { return p.Name }

// ExePath devuelve la ruta completa (vacía si no hay acceso).
func (p *Proc) ExePath() string {
	p.pathOnce.Do(func() {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		buf := make([]uint16, windows.MAX_LONG_PATH)
		n := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
			p.path = windows.UTF16ToString(buf[:n])
		}
	})
	return p.path
}

func (p *Proc) loadVersion() {
	p.verOnce.Do(func() {
		if path := p.ExePath(); path != "" {
			p.company, p.product, p.desc = winutil.FileVersion(path)
		}
	})
}

// Company devuelve CompanyName de la VersionInfo.
func (p *Proc) Company() string { p.loadVersion(); return p.company }

// Product devuelve ProductName de la VersionInfo.
func (p *Proc) Product() string { p.loadVersion(); return p.product }

// Description devuelve FileDescription de la VersionInfo.
func (p *Proc) Description() string { p.loadVersion(); return p.desc }

// Cmdline devuelve la línea de comandos (Windows 8.1+).
func (p *Proc) Cmdline() string {
	p.cmdOnce.Do(func() {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		size := uint32(4096)
		for i := 0; i < 3; i++ {
			buf := make([]byte, size)
			var ret uint32
			err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &ret)
			if err == nil {
				us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
				p.cmdline = us.String()
				return
			}
			if ret > size {
				size = ret
				continue
			}
			return
		}
	})
	return p.cmdline
}

// CreationTime devuelve la hora de creación (FILETIME en 100ns) o 0.
func (p *Proc) CreationTime() int64 {
	p.ctOnce.Do(func() {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		var c, e, k, u windows.Filetime
		if windows.GetProcessTimes(h, &c, &e, &k, &u) == nil {
			p.created = c.Nanoseconds()
		}
	})
	return p.created
}

// Snapshot enumera los procesos con Toolhelp32 (muy barato: no abre procesos).
func Snapshot() ([]*Proc, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	if err := windows.Process32First(h, &e); err != nil {
		return nil, err
	}
	out := make([]*Proc, 0, 256)
	for {
		if e.ProcessID != 0 {
			out = append(out, &Proc{PID: e.ProcessID, PPID: e.ParentProcessID, Name: windows.UTF16ToString(e.ExeFile[:])})
		}
		if err := windows.Process32Next(h, &e); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return out, err
		}
	}
	return out, nil
}

type cacheKey struct {
	pid, ppid uint32
	name      string
}

// Scanner mantiene una caché de procesos entre escaneos para que la ruta,
// VersionInfo y cmdline solo se lean la primera vez que aparece un proceso.
type Scanner struct {
	mu    sync.Mutex
	cache map[cacheKey]*Proc
}

// NewScanner crea un escáner.
func NewScanner() *Scanner { return &Scanner{cache: map[cacheKey]*Proc{}} }

// Scan devuelve todos los procesos y cuáles son nuevos desde el último escaneo.
func (s *Scanner) Scan() (all, fresh []*Proc, err error) {
	snap, err := Snapshot()
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[cacheKey]*Proc, len(snap))
	for _, p := range snap {
		k := cacheKey{p.PID, p.PPID, p.Name}
		if old, ok := s.cache[k]; ok {
			next[k] = old
			all = append(all, old)
			continue
		}
		next[k] = p
		all = append(all, p)
		fresh = append(fresh, p)
	}
	s.cache = next
	return all, fresh, nil
}

// Reset vacía la caché (al cambiar las reglas, todos vuelven a ser "nuevos").
func (s *Scanner) Reset() {
	s.mu.Lock()
	s.cache = map[cacheKey]*Proc{}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Finalización

var (
	ntdll              = windows.NewLazySystemDLL("ntdll.dll")
	procNtSuspendProc  = ntdll.NewProc("NtSuspendProcess")
	selfPID            = windows.GetCurrentProcessId()
)

func ntSuspend(h windows.Handle) {
	if procNtSuspendProc.Find() == nil {
		_, _, _ = procNtSuspendProc.Call(uintptr(h))
	}
}

// Descendants devuelve los descendientes de roots (sin incluirlos), evitando
// errores por reutilización de PID (el hijo debe ser posterior al padre) y
// excluyendo procesos críticos y navegadores.
func Descendants(all []*Proc, roots []*Proc) []*Proc {
	children := map[uint32][]*Proc{}
	for _, p := range all {
		children[p.PPID] = append(children[p.PPID], p)
	}
	seen := map[uint32]bool{}
	for _, r := range roots {
		seen[r.PID] = true
	}
	var out []*Proc
	queue := append([]*Proc{}, roots...)
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, c := range children[parent.PID] {
			if seen[c.PID] || c.PID == c.PPID {
				continue
			}
			if pc, cc := parent.CreationTime(), c.CreationTime(); pc != 0 && cc != 0 && cc < pc {
				continue // PID reutilizado: no es hijo real
			}
			seen[c.PID] = true
			if safety.IsCritical(c.Name) || safety.IsBrowser(c.Name) {
				continue
			}
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}

// KillResult resume una finalización.
type KillResult struct {
	Killed []string // "nombre (pid)"
	Failed []string // "nombre (pid): error"
}

// Kill suspende TODOS los procesos indicados y después los finaliza, para que
// ninguno tenga ocasión de relanzar a otro. Nunca toca procesos críticos ni
// al propio AppGuard.
func Kill(procs []*Proc) KillResult {
	var res KillResult
	type target struct {
		p *Proc
		h windows.Handle
	}
	var ts []target
	for _, p := range procs {
		if p.PID == selfPID || p.PID <= 4 || safety.IsCritical(p.Name) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
		if err != nil {
			h, err = windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, p.PID)
		}
		if err != nil {
			if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) { // ya no existe
				res.Failed = append(res.Failed, label(p)+": "+err.Error())
			}
			continue
		}
		ts = append(ts, target{p, h})
	}
	for _, t := range ts {
		ntSuspend(t.h)
	}
	for _, t := range ts {
		if err := windows.TerminateProcess(t.h, 1); err != nil {
			res.Failed = append(res.Failed, label(t.p)+": "+err.Error())
			continue
		}
		res.Killed = append(res.Killed, label(t.p))
	}
	deadline := time.Now().Add(3 * time.Second)
	for _, t := range ts {
		ms := time.Until(deadline).Milliseconds()
		if ms < 0 {
			ms = 0
		}
		_, _ = windows.WaitForSingleObject(t.h, uint32(ms))
		windows.CloseHandle(t.h)
	}
	return res
}

func label(p *Proc) string {
	return p.Name + " (" + itoa(p.PID) + ")"
}

func itoa(v uint32) string {
	if v == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

// InDirs indica si el ejecutable del proceso está dentro de alguna carpeta.
func InDirs(p *Proc, dirs []string) bool {
	path := p.ExePath()
	if path == "" {
		return false
	}
	for _, d := range dirs {
		if wpath.HasPrefix(path, d) {
			return true
		}
	}
	return false
}

// Lower es un atajo para comparar nombres.
func Lower(s string) string { return strings.ToLower(s) }
