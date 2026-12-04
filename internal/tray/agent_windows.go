//go:build windows

// Package tray es el agente de la bandeja del sistema: se ejecuta en la sesión
// de cada usuario (el servicio vive en la sesión 0 y no puede mostrar nada),
// lee los eventos que publica el servicio y los muestra como notificaciones
// de Windows según los ajustes de config.json.
package tray

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/events"
	"appguard/internal/logx"
	"appguard/internal/space"
	"appguard/internal/wpath"
)

const (
	wmTrayCallback = wmApp + 1
	wmShowNote     = wmApp + 2
	trayID         = 1

	cmdOpen     = 1
	cmdActivity = 2
	cmdSettings = 3
	cmdPause    = 4
	cmdQuit     = 5
)

// Options configura el agente.
type Options struct {
	// Open abre la interfaz en una página ("", "activity", "settings", "space").
	Open func(page string)
	// Poll es cada cuánto se miran los eventos (1 s por defecto).
	Poll time.Duration
}

// note es un aviso; page es la sección que abre al hacer clic.
type note struct{ title, body, page string }

type agent struct {
	opts           Options
	log            *logx.Logger
	hwnd           windows.HWND
	iconSm, iconLg windows.Handle
	taskbarCreated uint32

	mu        sync.Mutex
	queue     []note
	pausedTo  time.Time
	clickPage string // sección que abre el clic en el último aviso
	// balloon recibe lo que Windows dice del último aviso (solo en TestNote).
	balloon chan uint32
	class   string
	// checkingSpace: hay una comprobación de espacio en curso.
	checkingSpace atomic.Bool
}

// LogPath es el registro del agente (en el perfil del usuario: el agente no
// tiene permiso de escritura en ProgramData).
func LogPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return wpath.Join(base, "AppGuard", "tray.log")
}

// ErrAlreadyRunning indica que ya hay un agente en esta sesión.
var ErrAlreadyRunning = errors.New("el agente de la bandeja ya se está ejecutando en esta sesión")

var current *agent // el wndproc necesita llegar al agente

// Run ejecuta el agente hasta que el usuario lo cierra o termina la sesión.
func Run(opts Options) error {
	if opts.Poll <= 0 {
		opts.Poll = time.Second
	}
	if opts.Open == nil {
		opts.Open = func(string) {}
	}
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr(`Local\AppGuardTray`))))
	if h == 0 {
		return fmt.Errorf("CreateMutex: %w", err)
	}
	defer windows.CloseHandle(windows.Handle(h))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return ErrAlreadyRunning
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := &agent{opts: opts, log: logx.New(LogPath())}
	defer a.log.Close()
	a.log.Infof("agente de la bandeja iniciado (pid %d)", os.Getpid())
	current = a
	if err := a.createWindow(); err != nil {
		return err
	}
	a.iconSm = loadAppIcon(smCxSmIcon)
	a.iconLg = loadAppIcon(smCxIcon)
	if err := a.addIcon(); err != nil {
		// Explorer puede no estar listo justo al iniciar sesión: se reintenta.
		for i := 0; i < 20 && err != nil; i++ {
			time.Sleep(time.Second)
			err = a.addIcon()
		}
		if err != nil {
			return fmt.Errorf("no se pudo crear el icono de la bandeja: %w", err)
		}
	}
	defer a.removeIcon()

	stop := make(chan struct{})
	go a.watch(stop)
	defer close(stop)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *agent) createWindow() error {
	name := a.class
	if name == "" {
		name = "AppGuardTrayWindow"
	}
	cls := utf16Ptr(name)
	wc := wndClassEx{
		WndProc:   windows.NewCallback(wndProc),
		Instance:  moduleHandle(),
		ClassName: cls,
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", err)
	}
	// Ventana normal pero nunca visible: las ventanas "message-only" no
	// reciben TaskbarCreated (necesario para reaparecer si Explorer se reinicia).
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(utf16Ptr(brand.Name))), 0, 0, 0, 0, 0, 0, 0, uintptr(wc.Instance), 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %w", err)
	}
	a.hwnd = windows.HWND(hwnd)
	tc, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr("TaskbarCreated"))))
	a.taskbarCreated = uint32(tc)
	return nil
}

func (a *agent) baseData() notifyIconData {
	return notifyIconData{HWnd: a.hwnd, ID: trayID}
}

func (a *agent) addIcon() error {
	d := a.baseData()
	d.Flags = nifMessage | nifIcon | nifTip | nifShowTip
	d.CallbackMessage = wmTrayCallback
	d.Icon = a.iconSm
	copyUTF16(d.Tip[:], brand.Name+" — protegiendo este equipo")
	if err := shellNotify(nimAdd, &d); err != nil {
		return err
	}
	d.Version = notifyVersion4
	return shellNotify(nimSetVersion, &d)
}

func (a *agent) removeIcon() {
	d := a.baseData()
	_ = shellNotify(nimDelete, &d)
}

func (a *agent) showNote(n note) {
	d := a.baseData()
	d.Flags = nifInfo
	copyUTF16(d.InfoTitle[:], n.title)
	copyUTF16(d.Info[:], n.body)
	d.InfoFlags = niifUser | niifLargeIcon
	d.BalloonIcon = a.iconLg
	err := shellNotify(nimModify, &d)
	if err != nil {
		// El icono pudo desaparecer (Explorer reiniciado): se recrea y se reintenta.
		if a.addIcon() == nil {
			err = shellNotify(nimModify, &d)
		}
	}
	if err != nil {
		a.log.Warnf("no se pudo mostrar el aviso %q: %v", n.title, err)
		return
	}
	a.mu.Lock()
	a.clickPage = n.page
	if a.clickPage == "" {
		a.clickPage = "activity"
	}
	a.mu.Unlock()
	a.log.Infof("aviso: %s — %s", n.title, n.body)
}

func (a *agent) post(n note) {
	a.mu.Lock()
	a.queue = append(a.queue, n)
	a.mu.Unlock()
	procPostMessageW.Call(uintptr(a.hwnd), wmShowNote, 0, 0)
}

func (a *agent) paused() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.pausedTo)
}

func (a *agent) menu() {
	m, _, _ := procCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer procDestroyMenu.Call(m)
	add := func(id uintptr, text string, flags uintptr) {
		procAppendMenuW.Call(m, mfString|flags, id, uintptr(unsafe.Pointer(utf16Ptr(text))))
	}
	add(cmdOpen, "Abrir AppGuard", 0)
	add(cmdActivity, "Ver actividad reciente", 0)
	add(cmdSettings, "Ajustes de avisos…", 0)
	procAppendMenuW.Call(m, mfSeparator, 0, 0)
	if a.paused() {
		add(cmdPause, "Reanudar los avisos", 0)
	} else {
		add(cmdPause, "Silenciar avisos durante 1 hora", 0)
	}
	procAppendMenuW.Call(m, mfSeparator, 0, 0)
	add(cmdQuit, "Cerrar el icono de la bandeja", 0)
	procSetMenuDefaultItem.Call(m, cmdOpen, 0)
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(uintptr(a.hwnd))
	cmd, _, _ := procTrackPopupMenu.Call(m, tpmRightButton|tpmReturnCmd|tpmBottomAlign,
		uintptr(pt.X), uintptr(pt.Y), 0, uintptr(a.hwnd), 0)
	switch cmd {
	case cmdOpen:
		go a.opts.Open("")
	case cmdActivity:
		go a.opts.Open("activity")
	case cmdSettings:
		go a.opts.Open("settings")
	case cmdPause:
		a.mu.Lock()
		if time.Now().Before(a.pausedTo) {
			a.pausedTo = time.Time{}
		} else {
			a.pausedTo = time.Now().Add(time.Hour)
		}
		a.mu.Unlock()
	case cmdQuit:
		procDestroyWindow.Call(uintptr(a.hwnd))
	}
}

func wndProc(hwnd, umsg, wparam, lparam uintptr) uintptr {
	a := current
	switch uint32(umsg) {
	case wmTrayCallback:
		switch uint32(lparam & 0xffff) {
		case wmContextMenu:
			a.menu()
		case ninSelect, ninKeySelect, wmLButtonDblClk:
			go a.opts.Open("")
		case ninBalloonShow, ninBalloonHide, ninBalloonTime:
			switch uint32(lparam & 0xffff) {
			case ninBalloonShow:
				a.log.Infof("Windows ha mostrado el aviso")
			case ninBalloonTime:
				a.log.Infof("el aviso se cerró solo (o Windows no lo mostró)")
			}
			if a.balloon != nil {
				select {
				case a.balloon <- uint32(lparam & 0xffff):
				default:
				}
			}
		case ninBalloonClick:
			a.mu.Lock()
			page := a.clickPage
			a.mu.Unlock()
			if page == "" {
				page = "activity"
			}
			go a.opts.Open(page)
		}
		return 0
	case wmShowNote:
		a.mu.Lock()
		q := a.queue
		a.queue = nil
		a.mu.Unlock()
		if len(q) > 0 {
			a.showNote(q[len(q)-1]) // el agrupador ya resume; se muestra el último
		}
		return 0
	case wmEndSession:
		if wparam != 0 {
			a.removeIcon()
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	if a != nil && a.taskbarCreated != 0 && uint32(umsg) == a.taskbarCreated {
		_ = a.addIcon()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, umsg, wparam, lparam)
	return r
}

// ---------------------------------------------------------------------------
// Lectura de eventos

type settingsCache struct {
	path  string
	mod   time.Time
	size  int64
	cfg   *config.Config
	byExe map[string]string
}

func (s *settingsCache) get() *config.Config {
	st, err := os.Stat(s.path)
	if err != nil {
		if s.cfg == nil {
			s.cfg = config.Default()
			s.byExe = map[string]string{}
		}
		return s.cfg
	}
	if s.cfg != nil && st.ModTime().Equal(s.mod) && st.Size() == s.size {
		return s.cfg
	}
	cfg, err := config.Load(s.path)
	if err != nil {
		if s.cfg == nil {
			s.cfg = config.Default()
		}
		return s.cfg // se mantiene la anterior si está a medio escribir
	}
	s.cfg, s.mod, s.size = cfg, st.ModTime(), st.Size()
	s.byExe = map[string]string{}
	for _, t := range cfg.Targets {
		for _, n := range t.IFEONames {
			s.byExe[strings.ToLower(n)] = t.DisplayName
		}
	}
	return s.cfg
}

func (a *agent) watch(stop <-chan struct{}) {
	evT := events.NewTailer(config.EventsPath(), true)
	blT := events.NewTailer(config.BlockedLogPath(), true)
	batch := events.NewBatcher(1500*time.Millisecond, 30*time.Second)
	sc := &settingsCache{path: config.ConfigPath()}
	tick := time.NewTicker(a.opts.Poll)
	defer tick.Stop()
	nextSpace := time.Now().Add(lowSpaceFirst)
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		cfg := sc.get()
		n := cfg.Notify()
		now := time.Now()
		if now.After(nextSpace) {
			nextSpace = now.Add(lowSpaceEvery)
			if n.Enabled && n.WantsLowSpace() && !a.paused() && a.checkingSpace.CompareAndSwap(false, true) {
				go func() {
					defer a.checkingSpace.Store(false)
					a.checkLowSpace(now)
				}()
			}
		}
		if lines, err := evT.Poll(); err == nil {
			for _, l := range lines {
				e, ok := events.Parse(l)
				if !ok {
					continue
				}
				if e.Kind == events.KindUpdateAvailable && n.Enabled && !a.paused() {
					a.post(note{title: e.Title(), body: e.Body(), page: "settings"})
					continue
				}
				if (e.Kind == events.KindKill && n.Kills) || (e.Kind == events.KindRemoved && n.Removals) {
					batch.Add(e, now)
				}
			}
		}
		if lines, err := blT.Poll(); err == nil {
			for _, l := range lines {
				e, ok := events.ParseBlocked(l)
				if !ok || !n.BlockedLaunch {
					continue
				}
				e.Target = sc.byExe[strings.ToLower(e.Detail)]
				batch.Add(e, now)
			}
		}
		due := batch.Due(now)
		if len(due) == 0 || !n.Enabled || a.paused() {
			continue // se descartan (no se acumulan para después)
		}
		a.post(compose(due))
	}
}

// Comprobación de poco espacio: la primera poco después de iniciar sesión y
// luego cada media hora; como mucho un aviso al día por disco.
const (
	lowSpaceFirst = 2 * time.Minute
	lowSpaceEvery = 30 * time.Minute
)

func lowSpacePath() string { return wpath.Join(wpath.Dir(LogPath()), "lowspace.json") }

func (a *agent) checkLowSpace(now time.Time) {
	vols, err := space.Volumes()
	if err != nil {
		a.log.Warnf("no se pudo leer el espacio de los discos: %v", err)
		return
	}
	path := lowSpacePath()
	st := space.LoadLowSpace(path)
	due := space.LowSpaceDue(vols, st, now)
	if len(due) == 0 {
		return
	}
	if err := space.SaveLowSpace(path, st); err != nil {
		a.log.Warnf("no se pudo guardar el estado de los avisos de espacio: %v", err)
	}
	for _, v := range due {
		a.log.Infof("poco espacio en %s: %s libres de %s", v.Letter(), space.FormatBytes(v.Free), space.FormatBytes(v.Total))
	}
	// Un solo aviso con todos los discos: la bandeja solo enseña el último
	// de los que llegan a la vez, y cada disco ya queda avisado por hoy.
	a.post(lowSpaceNote(due))
}

// lowSpaceNote es el aviso de poco espacio de uno o varios discos.
func lowSpaceNote(due []space.Volume) note {
	n := note{page: "space"}
	if len(due) == 1 {
		v := due[0]
		n.title = "Queda poco espacio en " + v.Letter()
		n.body = fmt.Sprintf("Solo %s libres de %s. Pulsa para ver qué se puede liberar sin riesgo.", space.FormatBytes(v.Free), space.FormatBytes(v.Total))
		return n
	}
	var names, free []string
	for _, v := range due {
		names = append(names, v.Letter())
		free = append(free, fmt.Sprintf("%s %s libres", v.Letter(), space.FormatBytes(v.Free)))
	}
	n.title = "Queda poco espacio en " + strings.Join(names[:len(names)-1], ", ") + " y " + names[len(names)-1]
	n.body = strings.Join(free, " · ") + ". Pulsa para ver qué se puede liberar sin riesgo."
	return n
}

// compose resume uno o varios eventos en un aviso.
func compose(due []events.Event) note {
	if len(due) == 1 {
		return note{title: due[0].Title(), body: due[0].Body()}
	}
	var parts []string
	for _, e := range due {
		name := e.Target
		if name == "" {
			name = e.Detail
		}
		parts = append(parts, name)
	}
	return note{
		title: fmt.Sprintf("AppGuard ha actuado sobre %d apps", len(due)),
		body:  strings.Join(parts, ", ") + ". Haz clic para ver la actividad.",
	}
}

// NoteResult es lo que respondió Windows a un aviso de prueba.
type NoteResult int

const (
	NoteShown    NoteResult = iota // Windows lo mostró
	NoteTimedOut                   // se cerró sin mostrarse (o nadie lo vio)
	NoteNoAnswer                   // Windows no respondió nada
)

// TestNote muestra un aviso con un icono propio y temporal (independiente
// del agente que esté en marcha) y espera la respuesta de Windows.
func TestNote(title, body string, wait time.Duration) (NoteResult, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := &agent{log: logx.New(LogPath()), balloon: make(chan uint32, 4), class: "AppGuardTrayTest"}
	defer a.log.Close()
	current = a
	if err := a.createWindow(); err != nil {
		return NoteNoAnswer, err
	}
	defer procDestroyWindow.Call(uintptr(a.hwnd))
	a.iconSm = loadAppIcon(smCxSmIcon)
	a.iconLg = loadAppIcon(smCxIcon)
	if err := a.addIcon(); err != nil {
		return NoteNoAnswer, fmt.Errorf("no se pudo crear el icono: %w", err)
	}
	defer a.removeIcon()
	a.showNote(note{title: title, body: body})
	deadline := time.Now().Add(wait)
	var m msg
	for time.Now().Before(deadline) {
		for {
			r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
			if r == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		select {
		case c := <-a.balloon:
			if c == ninBalloonShow {
				return NoteShown, nil
			}
			return NoteTimedOut, nil
		case <-time.After(30 * time.Millisecond):
		}
	}
	return NoteNoAnswer, nil
}
