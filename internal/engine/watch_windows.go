//go:build windows

package engine

import (
	"context"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"appguard/internal/block"
	"appguard/internal/config"
	"appguard/internal/discover"
	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/persist"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

type regKind int

const (
	kUninstall regKind = iota
	kRun
	kIFEO
	kAppx
	kServices
	kTasks
)

func (k regKind) String() string {
	return [...]string{"programas instalados", "inicio automático", "IFEO", "paquetes de la Store", "servicios", "tareas programadas"}[k]
}

const regNotifyThreadAgnostic = 0x10000000

type regWatch struct {
	key     string
	kind    regKind
	subtree bool
	filter  uint32
	h       registry.Key
	ev      windows.Handle
}

func (e *Engine) regWatchList() []*regWatch {
	var ws []*regWatch
	add := func(k string, kind regKind, subtree bool, filter uint32) {
		ws = append(ws, &regWatch{key: k, kind: kind, subtree: subtree, filter: filter})
	}
	nameSet := uint32(windows.REG_NOTIFY_CHANGE_NAME | windows.REG_NOTIFY_CHANGE_LAST_SET)
	for _, r := range inventory.UninstallRoots() {
		add(r[0], kUninstall, true, nameSet)
	}
	add(`HKLM\SYSTEM\CurrentControlSet\Services`, kServices, false, windows.REG_NOTIFY_CHANGE_NAME)
	add(`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\Tree`, kTasks, true, windows.REG_NOTIFY_CHANGE_NAME)
	hasIFEO, hasAppx := false, false
	for _, c := range e.snapshotTargets() {
		hasIFEO = hasIFEO || c.t.BlockIFEO
		hasAppx = hasAppx || len(c.t.Appx) > 0
	}
	if hasIFEO {
		add(block.IFEOKeys()[0], kIFEO, true, nameSet)
	}
	if hasAppx {
		add(`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Appx\AppxAllUserStore\Applications`, kAppx, false, windows.REG_NOTIFY_CHANGE_NAME)
	}
	for _, k := range persist.RunKeys() {
		add(k, kRun, false, windows.REG_NOTIFY_CHANGE_LAST_SET)
	}
	if len(ws) > 60 {
		ws = ws[:60]
	}
	return ws
}

func (w *regWatch) arm() error {
	return windows.RegNotifyChangeKeyValue(windows.Handle(w.h), w.subtree, w.filter|regNotifyThreadAgnostic, w.ev, true)
}

func (w *regWatch) close() {
	if w.h != 0 {
		w.h.Close()
		w.h = 0
	}
	if w.ev != 0 {
		windows.CloseHandle(w.ev)
		w.ev = 0
	}
}

// regLoop espera cambios en el registro sin consumir CPU.
func (e *Engine) regLoop(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for ctx.Err() == nil {
		var active []*regWatch
		for _, w := range e.regWatchList() {
			k, err := winutil.ParseKey(w.key)
			if err != nil {
				continue
			}
			h, err := registry.OpenKey(k.Root, k.Path, registry.NOTIFY|registry.WOW64_64KEY)
			if err != nil {
				continue
			}
			w.h = h
			if w.ev, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
				w.close()
				continue
			}
			if err := w.arm(); err != nil {
				w.close()
				continue
			}
			active = append(active, w)
		}
		e.log.Debugf("vigilando %d claves del registro", len(active))
		handles := make([]windows.Handle, 0, len(active)+2)
		for _, w := range active {
			handles = append(handles, w.ev)
		}
		handles = append(handles, e.regRebuild, e.stopEv)
		stop := false
	wait:
		for {
			idx, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil {
				e.log.Warnf("espera del registro: %v", err)
				time.Sleep(time.Second)
				break
			}
			i := int(idx - windows.WAIT_OBJECT_0)
			switch {
			case i == len(active):
				break wait
			case i == len(active)+1:
				stop = true
				break wait
			case i >= 0 && i < len(active):
				w := active[i]
				_ = w.arm()
				select {
				case e.regEvents <- w.kind:
				default:
				}
			}
		}
		for _, w := range active {
			w.close()
		}
		if stop {
			return
		}
	}
}

// regDebouncer agrupa ráfagas de cambios (un instalador toca muchas claves).
func (e *Engine) regDebouncer(ctx context.Context) {
	for {
		var first regKind
		select {
		case <-ctx.Done():
			return
		case first = <-e.regEvents:
		}
		kinds := map[regKind]bool{first: true}
		timer := time.NewTimer(700 * time.Millisecond)
	collect:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case k := <-e.regEvents:
				kinds[k] = true
			case <-timer.C:
				break collect
			}
		}
		e.onRegistryChange(kinds)
	}
}

func (e *Engine) onRegistryChange(kinds map[regKind]bool) {
	targets := e.snapshotTargets()
	if len(targets) == 0 {
		return
	}
	var names []string
	for k := range kinds {
		names = append(names, k.String())
	}
	reason := "cambio en " + strings.Join(names, ", ")
	if kinds[kIFEO] {
		for _, c := range targets {
			if !c.t.BlockIFEO {
				continue
			}
			for _, n := range c.t.IFEONames {
				if !block.IFEOIntact(n) && block.SetIFEO(n) == nil {
					e.log.Eventf(logx.Warn, "[%s] alguien quitó el bloqueo IFEO de %s; restaurado", c.t.DisplayName, n)
				}
			}
		}
	}
	if kinds[kUninstall] || kinds[kRun] || kinds[kServices] || kinds[kTasks] || kinds[kAppx] {
		// La comprobación real (plan + rastros) la hace el worker; solo se
		// encola si hay indicios para no recalcular planes sin motivo.
		env := discover.NewEnv()
		for _, c := range targets {
			if kinds[kAppx] && len(c.t.Appx) > 0 {
				e.request(c.t.ID, reason)
				continue
			}
			if c.t.Action == config.ActionKill && !c.t.CutPersistence {
				continue
			}
			pl := discover.BuildPlan(c.t, env)
			if len(pl.Uninstall) > 0 || len(pl.Services) > 0 || len(pl.RunEntries) > 0 || hasEnabledTask(pl) {
				e.request(c.t.ID, reason)
			}
		}
	}
}

func hasEnabledTask(pl *discover.Plan) bool {
	for _, t := range pl.Tasks {
		if t.Enabled || pl.Target.Action == config.ActionRemove {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Carpetas

type dirWatch struct {
	dir     string
	h       windows.Handle
	ev      windows.Handle
	ov      *windows.Overlapped
	buf     []byte
	targets map[string]string // ruta hija en minúsculas -> id del objetivo
}

func (w *dirWatch) arm() error {
	return windows.ReadDirectoryChanges(w.h, &w.buf[0], uint32(len(w.buf)), false,
		windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_FILE_NAME, nil, w.ov, 0)
}

func (w *dirWatch) close() {
	if w.h != 0 {
		_ = windows.CancelIoEx(w.h, nil)
		windows.CloseHandle(w.h)
		w.h = 0
	}
	if w.ev != 0 {
		windows.CloseHandle(w.ev)
		w.ev = 0
	}
}

func (e *Engine) dirWatchList() []*dirWatch {
	byParent := map[string]*dirWatch{}
	var order []string
	e.mu.RLock()
	profiles := e.profiles
	e.mu.RUnlock()
	for _, c := range e.snapshotTargets() {
		var paths []string
		paths = append(paths, c.dirs...)
		if c.t.Action == config.ActionRemove {
			for _, x := range c.t.ExtraPaths {
				for _, p := range discover.ExpandProfilePath(x, profiles) {
					paths = append(paths, wpath.Norm(winutil.ExpandEnv(p)))
				}
			}
		}
		for _, p := range paths {
			parent := wpath.Dir(p)
			if parent == "" || !winutil.PathExists(parent) {
				continue
			}
			k := wpath.Lower(parent)
			w, ok := byParent[k]
			if !ok {
				w = &dirWatch{dir: parent, targets: map[string]string{}}
				byParent[k] = w
				order = append(order, k)
			}
			w.targets[wpath.Lower(p)] = c.t.ID
		}
	}
	var out []*dirWatch
	for _, k := range order {
		out = append(out, byParent[k])
	}
	if len(out) > 60 {
		e.log.Warnf("demasiadas carpetas que vigilar (%d); se vigilan las 60 primeras", len(out))
		out = out[:60]
	}
	return out
}

// dirLoop detecta la creación de carpetas de instalación.
func (e *Engine) dirLoop(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for ctx.Err() == nil {
		var active []*dirWatch
		for _, w := range e.dirWatchList() {
			p, _ := windows.UTF16PtrFromString(w.dir)
			h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
				windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
				windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
			if err != nil {
				continue
			}
			w.h = h
			if w.ev, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
				w.close()
				continue
			}
			w.ov = &windows.Overlapped{HEvent: w.ev}
			w.buf = make([]byte, 32*1024)
			if err := w.arm(); err != nil {
				w.close()
				continue
			}
			active = append(active, w)
		}
		e.log.Debugf("vigilando %d carpetas", len(active))
		handles := make([]windows.Handle, 0, len(active)+2)
		for _, w := range active {
			handles = append(handles, w.ev)
		}
		handles = append(handles, e.dirRebuild, e.stopEv)
		stop := false
	wait:
		for {
			idx, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil {
				time.Sleep(time.Second)
				break
			}
			i := int(idx - windows.WAIT_OBJECT_0)
			switch {
			case i == len(active):
				break wait
			case i == len(active)+1:
				stop = true
				break wait
			case i >= 0 && i < len(active):
				w := active[i]
				var n uint32
				if windows.GetOverlappedResult(w.h, w.ov, &n, false) == nil && n > 0 {
					e.onDirChanges(w, w.buf[:n])
				}
				if err := w.arm(); err != nil {
					break wait // la carpeta padre desapareció: reconstruir
				}
			}
		}
		for _, w := range active {
			w.close()
		}
		if stop {
			return
		}
	}
}

func (e *Engine) onDirChanges(w *dirWatch, buf []byte) {
	off := 0
	for off+12 <= len(buf) {
		info := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[off]))
		nameLen := int(info.FileNameLength / 2)
		if off+12+nameLen*2 > len(buf) {
			return
		}
		name := windows.UTF16ToString(unsafe.Slice(&info.FileName, nameLen))
		if info.Action == windows.FILE_ACTION_ADDED || info.Action == windows.FILE_ACTION_RENAMED_NEW_NAME {
			full := wpath.Join(w.dir, name)
			if id, ok := w.targets[wpath.Lower(full)]; ok {
				go func(full, id string) {
					time.Sleep(300 * time.Millisecond) // el tombstone propio también genera evento
					if block.IsTombstone(full) {
						return
					}
					e.request(id, "carpeta creada: "+full)
				}(full, id)
			}
		}
		if info.NextEntryOffset == 0 {
			return
		}
		off += int(info.NextEntryOffset)
	}
}
