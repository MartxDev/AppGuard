// Package gui es la interfaz gráfica nativa de AppGuard: Gio (renderizado por
// GPU con Direct3D 11 en Windows, sin CGO) con un diseño inspirado en Zed.
// Habla con el sistema solo a través de core.Backend y de Setup, así que
// también funciona en modo demostración en cualquier sistema.
package gui

import (
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/events"
)

// WindowClass es la clase de la ventana (para encontrarla desde otra instancia).
const WindowClass = "AppGuard.GUI"

// SetupInfo describe la instalación de AppGuard.
type SetupInfo struct {
	Installed   bool
	Version     string
	Dir         string
	RunningFrom bool
	TrayAtLogon bool
	Desktop     bool
}

// SetupOptions son las opciones del asistente de instalación.
type SetupOptions struct {
	Desktop bool
	Tray    bool
}

// Setup instala y desinstala AppGuard (lo implementa internal/setup).
type Setup interface {
	Info() SetupInfo
	Install(o SetupOptions, out io.Writer) error
	Uninstall(keepData bool, out io.Writer) error
	SetTrayAtLogon(on bool) error
	// LaunchInstalled abre la copia instalada y la actual debe cerrarse.
	LaunchInstalled() error
	// TestNotification envía un aviso real de Windows como el usuario (igual
	// que la bandeja) y devuelve un error si Windows no lo muestra.
	TestNotification() error
}

// Options configura la interfaz.
type Options struct {
	Backend core.Backend
	Setup   Setup // nil = sin instalador (se simula en modo demo)
	Version string
	Page    string // sección inicial: home, targets, block, uninstall, space, activity, settings
	// ConfirmUninstall abre directamente la confirmación para desinstalar
	// AppGuard (cuando se lanza desde "Aplicaciones instaladas").
	ConfirmUninstall bool
	// OnWindow recibe el identificador nativo de la ventana (HWND en Windows).
	OnWindow func(handle uintptr)
	// OnError recibe el error si la interfaz se cierra por un fallo (antes de
	// terminar el proceso).
	OnError func(error)
	// Updater busca e instala versiones nuevas (nil = sin actualizaciones;
	// en modo demo se simula).
	Updater Updater
}

// View es una pantalla dentro de una sección.
type View interface {
	Title() string
	Layout(gtx C) D
}

// shower lo implementan las vistas que se refrescan al volver a verse.
type shower interface{ OnShow() }

// reloader lo implementan las páginas que muestran datos del servicio.
type reloader interface{ Reload() }

type section struct {
	id, title string
	icon      iconName
	root      func() View
	stack     []View
	nav       widget.Clickable
}

func (s *section) top() View { return s.stack[len(s.stack)-1] }

// App es el estado de la interfaz. Todo se modifica en el hilo de la UI; el
// trabajo lento corre en goroutines que devuelven el resultado con post.
type App struct {
	w    *app.Window
	th   *material.Theme
	b    core.Backend
	opts Options

	mu    sync.Mutex
	posts []func()

	sections []*section
	cur      int
	crumbs   []widget.Clickable

	// Estado global que se muestra en el marco.
	svc        string
	nTargets   int
	notify     config.Notifications
	setup      SetupInfo
	lastEvent  time.Time
	eventsSeen bool
	installing bool // asistente de instalación a pantalla completa
	wizard     *setupWizard
	upd        Updater
	updS       updState
	// stateUpdated: última versión de state.json vista (para refrescar).
	stateUpdated time.Time

	toasts []*toast
	pal    *palette
	dialog *dialog
	palBtn widget.Clickable
	// Controles de la ventana (barra de título propia).
	minBtn, maxBtn, closeBtn widget.Clickable
	winMode                  app.WindowMode
	svcBtn                   widget.Clickable
	backBtn                  widget.Clickable
	sideBtn                  widget.Clickable
	closing                  bool
	hwnd                     uintptr   // ventana nativa (para los diálogos de archivo)
	icons                    *appIcons // iconos reales de las apps
	// footerH: alto de la barra de acciones fija de la vista actual (si la
	// tiene), para que los avisos flotantes no la tapen.
	footerH int
	// spaceLast: el último análisis de cada disco (mientras la ventana siga
	// abierta), para volver a él sin repetirlo.
	spaceLast map[string]*spaceSession
}

// Run abre la ventana. Al cerrarla termina el proceso: app.Main de Gio no
// vuelve nunca en Windows, así que sin la salida explícita el proceso se
// quedaría vivo en segundo plano tras cada cierre. Si la interfaz falla, se
// llama antes a opts.OnError.
func Run(opts Options) error {
	app.ID = WindowClass
	// La interfaz asigna mucho por fotograma pero retiene poco: un recolector
	// algo más frecuente mantiene la memoria baja sin coste apreciable.
	debug.SetGCPercent(50)
	a := newApp(opts, new(app.Window))
	a.w.Option(
		app.Title(brand.Name),
		app.Size(unit.Dp(1240), unit.Dp(800)),
		app.Decorated(false), // la barra superior de AppGuard hace de barra de título
		app.MinSize(unit.Dp(940), unit.Dp(600)),
	)
	go a.ticker()

	go func() {
		code := 0
		if err := a.loop(); err != nil {
			code = 1
			if opts.OnError != nil {
				opts.OnError(err)
			}
		}
		os.Exit(code)
	}()
	app.Main() // no vuelve
	return nil
}

// newApp prepara el estado de la interfaz. w puede ser nil (renderizado sin
// ventana, en los tests).
func newApp(opts Options, w *app.Window) *App {
	a := &App{b: opts.Backend, opts: opts, th: newTheme(), notify: config.DefaultNotifications(), svc: "…", w: w}
	if a.b.IsDemo() {
		a.icons = newAppIcons("") // la demo no guarda nada
	} else {
		a.icons = newAppIcons(filepath.Join(config.DataDir(), "icons"))
	}
	a.buildSections()
	a.pal = newPalette(a)
	if opts.Setup != nil {
		a.setup = opts.Setup.Info()
	} else if a.b.IsDemo() {
		a.setup = SetupInfo{Installed: true, Version: opts.Version, Dir: `C:\Program Files\AppGuard`, TrayAtLogon: true}
	}
	// Asistente: si no está instalado, o si se ejecuta otra copia (actualizar).
	if opts.Setup != nil && !a.b.IsDemo() && !opts.ConfirmUninstall && (!a.setup.Installed || !a.setup.RunningFrom) {
		a.installing = true
		a.wizard = newSetupWizard(a)
	}
	a.goPage(opts.Page)
	if opts.ConfirmUninstall {
		a.askSelfUninstall()
	}
	a.upd = opts.Updater
	if a.upd == nil && a.b.IsDemo() {
		a.upd = newDemoUpdater(opts.Version)
	}
	a.refreshGlobal()
	a.loadUpdates()
	return a
}

// invalidate pide un fotograma nuevo.
func (a *App) invalidate() {
	if a.w != nil {
		a.w.Invalidate()
	}
}

// closeWindow cierra la ventana (al terminar la instalación o desinstalación).
func (a *App) closeWindow() {
	if a.w != nil {
		a.w.Perform(system.ActionClose)
	}
}

func (a *App) buildSections() {
	a.sections = []*section{
		{id: "home", title: "Inicio", icon: icHome, root: func() View { return newHome(a) }},
		{id: "targets", title: "Apps vigiladas", icon: icShield, root: func() View { return newTargets(a) }},
		{id: "block", title: "Bloquear una app", icon: icBan, root: func() View { return newSource(a, modeBlock) }},
		{id: "uninstall", title: "Desinstalar limpio", icon: icTrash, root: func() View { return newSource(a, modeUninstall) }},
		{id: "space", title: "Liberar espacio", icon: icDrive, root: func() View { return newSpaceHome(a) }},
		{id: "activity", title: "Actividad", icon: icActivity, root: func() View { return newActivity(a) }},
		{id: "settings", title: "Ajustes", icon: icSliders, root: func() View { return newSettings(a) }},
	}
	for _, s := range a.sections {
		s.stack = []View{s.root()}
	}
}

func (a *App) loop() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("error interno de la interfaz: %v\n%s", r, debug.Stack())
		}
	}()
	var ops op.Ops
	for {
		switch e := a.w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		default:
			if h, ok := viewHandle(e); ok && h != 0 {
				a.hwnd = h
				styleWindow(h)
				if a.opts.OnWindow != nil {
					a.opts.OnWindow(h)
				}
			}
		case app.ConfigEvent:
			a.winMode = e.Config.Mode
		case app.FrameEvent:
			a.drain()
			gtx := app.NewContext(&ops, e)
			a.frame(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// post ejecuta f en el hilo de la UI en el próximo fotograma.
func (a *App) post(f func()) {
	a.mu.Lock()
	a.posts = append(a.posts, f)
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) drain() {
	a.mu.Lock()
	ps := a.posts
	a.posts = nil
	a.mu.Unlock()
	for _, f := range ps {
		f()
	}
}

// async ejecuta work en segundo plano; la función que devuelve se aplica en
// el hilo de la UI. Un pánico en work se convierte en un aviso, no en un cierre.
func (a *App) async(work func() func()) {
	go func() {
		var done func()
		func() {
			defer func() {
				if r := recover(); r != nil {
					msg := fmt.Sprint(r)
					done = func() { a.toast(toastError, "Error inesperado", msg) }
				}
			}()
			done = work()
		}()
		if done != nil {
			a.post(done)
		} else {
			a.invalidate()
		}
	}()
}

// ticker refresca el estado global y los eventos del servicio.
func (a *App) ticker() {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for range t.C {
		a.refreshGlobal()
	}
}

// refreshGlobal lee servicio, nº de objetivos, ajustes y eventos nuevos.
func (a *App) refreshGlobal() {
	a.async(func() func() {
		svc := a.b.ServiceStatus()
		n := 0
		notify := config.DefaultNotifications()
		if cfg, err := a.b.LoadConfig(); err == nil {
			for _, t := range cfg.Targets {
				if t.Action.Watches() {
					n++
				}
			}
			notify = cfg.Notify()
		}
		evs, _ := a.b.RecentEvents(20)
		stUpdated := a.b.LoadState().Updated
		var info SetupInfo
		if a.opts.Setup != nil {
			info = a.opts.Setup.Info()
		}
		return func() {
			a.svc, a.nTargets, a.notify = svc, n, notify
			if a.opts.Setup != nil {
				a.setup = info
			}
			fresh := a.newEvents(evs)
			// Si el servicio ha anotado algo, la página abierta se actualiza
			// sola (contadores, última detección, actividad).
			if fresh || !stUpdated.Equal(a.stateUpdated) {
				a.stateUpdated = stUpdated
				if r, ok := a.section().top().(reloader); ok {
					r.Reload()
				}
			}
		}
	})
}

// newEvents muestra como aviso interno lo que haya hecho el servicio desde
// la última vez (solo mientras la ventana está abierta).
func (a *App) newEvents(evs []events.Event) (fresh bool) {
	var news []events.Event
	for _, e := range evs {
		if e.Time.After(a.lastEvent) {
			news = append(news, e)
		}
	}
	if len(evs) > 0 {
		a.lastEvent = evs[len(evs)-1].Time
	}
	if !a.eventsSeen { // la primera lectura solo marca el punto de partida
		a.eventsSeen = true
		return false
	}
	for _, e := range news {
		if e.Kind.IsUpdate() {
			a.loadUpdates() // el servicio ha comprobado o instalado
			break
		}
	}
	if !a.notify.Enabled {
		return len(news) > 0
	}
	for _, e := range news {
		if e.Kind == events.KindUpdated {
			continue // lo dice ya la propia ventana nueva
		}
		if (e.Kind == events.KindKill && !a.notify.Kills) || (e.Kind == events.KindRemoved && !a.notify.Removals) ||
			(e.Kind == events.KindBlocked && !a.notify.BlockedLaunch) {
			continue
		}
		a.toast(toastWarn, e.Title(), e.Body())
	}
	return len(news) > 0
}

// ---------------------------------------------------------------------------
// Navegación

func (a *App) section() *section { return a.sections[a.cur] }

func (a *App) goPage(id string) {
	for i, s := range a.sections {
		if s.id == id {
			a.switchTo(i)
			return
		}
	}
}

// finished lo implementan las vistas que cierran un flujo (una desinstalación
// o un bloqueo ya aplicados): al salir de ellas no tiene sentido volver.
type finished interface{ Finished() bool }

// resetIfFinished devuelve la sección a una raíz nueva (que vuelve a cargar
// sus datos) si su vista actual es el final de un flujo.
func (a *App) resetIfFinished(i int) bool {
	s := a.sections[i]
	if f, ok := s.top().(finished); ok && f.Finished() {
		s.stack = []View{s.root()}
		return true
	}
	return false
}

// switchTo cambia de sección. Si se deja atrás un flujo terminado, esa
// sección vuelve a empezar la próxima vez.
func (a *App) switchTo(i int) {
	if i != a.cur {
		a.resetIfFinished(a.cur)
	}
	a.cur = i
	a.showTop()
}

func (a *App) sectionIndex(id string) int {
	for i, s := range a.sections {
		if s.id == id {
			return i
		}
	}
	return 0
}

// goRoot vuelve a la raíz de una sección (y la recrea para refrescarla).
func (a *App) goRoot(id string) {
	i := a.sectionIndex(id)
	a.resetIfFinished(a.cur)
	s := a.sections[i]
	s.stack = []View{s.root()}
	a.cur = i
	a.showTop()
}

func (a *App) push(v View) {
	s := a.section()
	s.stack = append(s.stack, v)
	a.showTop()
}

// topBusy indica que la vista actual está trabajando y no debe cerrarse.
func (a *App) topBusy() bool {
	if b, ok := a.section().top().(busy); ok && b.Busy() {
		a.toast(toastInfo, "Espera a que termine", "Hay una operación en curso en esta pantalla.")
		return true
	}
	return false
}

func (a *App) pop() {
	s := a.section()
	if len(s.stack) > 1 && !a.topBusy() {
		s.stack = s.stack[:len(s.stack)-1]
		a.showTop()
	}
}

func (a *App) popTo(n int) {
	s := a.section()
	if n >= 1 && n < len(s.stack) && !a.topBusy() {
		s.stack = s.stack[:n]
		a.showTop()
	}
}

func (a *App) showTop() {
	if sh, ok := a.section().top().(shower); ok {
		sh.OnShow()
	}
	a.invalidate()
}

// ---------------------------------------------------------------------------
// Marco: barra de título, lateral, contenido, barra de estado y capas

func (a *App) frame(gtx C) {
	paint.Fill(gtx.Ops, colBg)
	a.footerH = 0
	// Área raíz para atajos de teclado globales.
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, a)
	area.Pop()
	a.handleKeys(gtx)
	a.handleWindowControls(gtx)

	if a.installing && a.wizard != nil {
		a.wizard.Layout(gtx)
		a.windowChrome(gtx)
	} else {
		a.handleNav(gtx)
		layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(a.titleBar),
			layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(a.sidebar),
					layout.Rigid(func(gtx C) D { return vline(gtx, colBorderSoft) }),
					layout.Flexed(1, func(gtx C) D {
						return a.section().top().Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
			layout.Rigid(a.statusBar),
		)
	}
	if a.pal.open {
		a.pal.Layout(gtx)
	}
	if a.dialog != nil {
		a.dialog.Layout(gtx)
	}
	a.layoutToasts(gtx)
}

func (a *App) handleKeys(gtx C) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "K", Required: key.ModShortcut},
			key.Filter{Name: "P", Required: key.ModShortcut | key.ModShift},
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: "1", Required: key.ModShortcut},
			key.Filter{Name: "2", Required: key.ModShortcut},
			key.Filter{Name: "3", Required: key.ModShortcut},
			key.Filter{Name: "4", Required: key.ModShortcut},
			key.Filter{Name: "5", Required: key.ModShortcut},
			key.Filter{Name: "6", Required: key.ModShortcut},
			key.Filter{Name: "7", Required: key.ModShortcut},
			key.Filter{Name: ",", Required: key.ModShortcut},
		)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "K", "P":
			if !a.installing {
				a.pal.toggle(gtx)
			}
		case key.NameEscape:
			switch {
			case a.pal.open:
				a.pal.close()
			case a.dialog != nil:
				a.dialog = nil
			case !a.installing:
				a.pop()
			}
		case ",":
			if !a.installing {
				a.goPage("settings")
			}
		default:
			if !a.installing && len(e.Name) == 1 && e.Name[0] >= '1' && e.Name[0] <= '7' {
				a.switchTo(int(e.Name[0] - '1'))
			}
		}
	}
}

// navClick es un clic en una sección de la barra lateral.
func (a *App) navClick(i int) {
	switch {
	case a.cur == i && a.resetIfFinished(i):
		a.showTop() // flujo terminado: la sección empieza de nuevo
	case a.cur == i && len(a.sections[i].stack) > 1:
		a.popTo(1) // un segundo clic vuelve a la raíz
	default:
		a.switchTo(i)
	}
}

func (a *App) handleNav(gtx C) {
	for i, s := range a.sections {
		if s.nav.Clicked(gtx) {
			a.navClick(i)
		}
	}
	if a.palBtn.Clicked(gtx) {
		a.pal.toggle(gtx)
	}
	if a.backBtn.Clicked(gtx) {
		a.pop()
	}
	if a.svcBtn.Clicked(gtx) {
		a.goPage("settings")
	}
	s := a.section()
	for i := range a.crumbs {
		if i < len(s.stack) && a.crumbs[i].Clicked(gtx) {
			a.popTo(i + 1)
		}
	}
}

func (a *App) breadcrumbs(gtx C, s *section) D {
	var items []layout.FlexChild
	items = append(items, layout.Rigid(iconW(s.icon, 14, colMuted)), layout.Rigid(spacer(6, 0)))
	for i, v := range s.stack {
		i, v := i, v
		last := i == len(s.stack)-1
		title := v.Title()
		if i == 0 {
			title = s.title
		}
		if i > 0 {
			items = append(items, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, iconW(icChevR, 12, colPlaceholder))
			}))
		}
		items = append(items, layout.Rigid(func(gtx C) D {
			col := colMuted
			w := font.Normal
			if last {
				col, w = colText, font.Medium
			}
			if last {
				return a.text(gtx, textStyle{size: sizeBody, color: col, weight: w, lines: 1}, title)
			}
			return a.crumbs[i].Layout(gtx, func(gtx C) D {
				if a.crumbs[i].Hovered() {
					col = colText
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return a.text(gtx, textStyle{size: sizeBody, color: col, weight: w, lines: 1}, title)
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

func (a *App) paletteButton(gtx C) D {
	return a.palBtn.Layout(gtx, func(gtx C) D {
		bg := colSurface
		if a.palBtn.Hovered() {
			bg = colHover
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, colBorder, 8)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 7}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icSearch, 13, colPlaceholder)),
						layout.Rigid(spacer(6, 0)),
						layout.Rigid(a.label("Buscar acciones…", sizeSmall, colPlaceholder)),
						layout.Rigid(spacer(28, 0)),
						layout.Rigid(func(gtx C) D { return a.kbd(gtx, "Ctrl") }),
						layout.Rigid(spacer(3, 0)),
						layout.Rigid(func(gtx C) D { return a.kbd(gtx, "K") }),
					)
				})
			})
	})
}

func (a *App) sidebar(gtx C) D {
	w := gtx.Dp(232)
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	paint.FillShape(gtx.Ops, colChrome, clip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Op())
	return layout.Inset{Top: 14, Bottom: 12, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				var rows []layout.FlexChild
				for i, s := range a.sections {
					i, s := i, s
					rows = append(rows, layout.Rigid(func(gtx C) D { return a.navItem(gtx, i, s) }))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			}),
			layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
			layout.Rigid(a.serviceCard),
		)
	})
}

func (a *App) navItem(gtx C, i int, s *section) D {
	sel := i == a.cur
	return layout.Inset{Bottom: 2}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return rowClick(gtx, &s.nav, sel, func(gtx C) D {
			return layout.Inset{Top: 9, Bottom: 9, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
				col := colMuted
				if sel || s.nav.Hovered() {
					col = colText
				}
				ic := colMuted
				if sel {
					ic = colAccent
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(iconW(s.icon, 16, ic)),
					layout.Rigid(spacer(10, 0)),
					layout.Flexed(1, func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeBody, color: col, weight: font.Medium, lines: 1}, s.title)
					}),
					layout.Rigid(func(gtx C) D {
						if s.id == "targets" && a.nTargets > 0 {
							return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, lines: 1}, fmt.Sprint(a.nTargets))
						}
						return D{}
					}),
				)
			})
		})
	})
}

// svcColor devuelve el color del estado del servicio.
func svcColor(s string) colorName {
	switch s {
	case "en ejecución":
		return cnSuccess
	case "no instalado", "detenido":
		return cnError
	case "…", "desconocido":
		return cnMuted
	}
	return cnWarning
}

func (a *App) serviceCard(gtx C) D {
	return a.svcBtn.Layout(gtx, func(gtx C) D {
		bg := rgb(0x141518)
		if a.svcBtn.Hovered() {
			bg = colHover
		}
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, colBorderSoft, 10)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return haloDot(gtx, svcColor(a.svc).c(), 8) }),
								layout.Rigid(spacer(10, 0)),
								layout.Rigid(a.bold("Vigilancia", sizeSmall, colText)),
							)
						}),
						layout.Rigid(spacer(0, 3)),
						layout.Rigid(a.label("Servicio "+a.svc, sizeXS, colMuted)),
					)
				})
			})
	})
}

func (a *App) statusBar(gtx C) D {
	h := gtx.Dp(28)
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, colChrome, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
			item := func(ic iconName, col colorName, s string) layout.FlexChild {
				return layout.Rigid(func(gtx C) D {
					return layout.Inset{Right: 16}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(iconW(ic, 12, col.c())),
							layout.Rigid(spacer(5, 0)),
							layout.Rigid(a.label(s, sizeXS, colMuted)),
						)
					})
				})
			}
			notif := "Avisos activados"
			nic := icBell
			if !a.notify.Enabled {
				notif, nic = "Avisos desactivados", icBellOff
			}
			apps := fmt.Sprintf("%d apps vigiladas", a.nTargets)
			if a.nTargets == 1 {
				apps = "1 app vigilada"
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				item(icPower, svcColor(a.svc), "Servicio "+a.svc),
				item(icShield, cnMuted, apps),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				item(nic, cnMuted, notif),
				layout.Rigid(a.label(versionLabel(a.opts.Version), sizeXS, colPlaceholder)),
			)
		})
	})
}

func versionLabel(v string) string {
	if v == "" || v == "dev" {
		return "AppGuard · desarrollo"
	}
	return "AppGuard " + strings.TrimPrefix(v, "v")
}
