package gui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/inventory"
	"appguard/internal/logx"
)

type runMode int

const (
	runApply runMode = iota
	runDry
	runUnblock
	runUninstall
)

type runLine struct {
	lv  logx.Level
	msg string
	at  time.Time
}

// runView ejecuta el pipeline y muestra cada paso en directo.
type runView struct {
	a       *App
	t       config.Target
	mode    runMode
	save    bool
	started time.Time
	ended   time.Time
	lines   []runLine
	list    widget.List
	done    bool
	res     core.ApplyResult
	errs    []string
	svc     string

	homeBtn, targetsBtn, againBtn, svcBtn widget.Clickable
	installing                            bool
	page                                  widget.List
	logBtn                                widget.Clickable
	logOpen                               bool
}

func newRun(a *App, t config.Target, mode runMode, save bool) *runView {
	v := &runView{a: a, t: t, mode: mode, save: save}
	v.list.Axis = layout.Vertical
	v.list.ScrollToEnd = true
	v.page.Axis = layout.Vertical
	// El icono se saca antes de empezar: al desinstalar, el ejecutable
	// desaparece.
	a.icons.preload(t)
	v.start()
	return v
}

func (v *runView) Title() string {
	switch v.mode {
	case runDry:
		return "Simulación"
	case runUnblock:
		return "Desbloquear"
	case runUninstall:
		return "Desinstalando"
	}
	return "Aplicando"
}

// Busy impide volver atrás mientras trabaja.
func (v *runView) Busy() bool { return !v.done }

// Finished: una acción real terminada cierra el flujo (la simulación no: desde
// ella se vuelve a la revisión para aplicar).
func (v *runView) Finished() bool { return v.done && v.mode != runDry }

func (v *runView) add(e logx.Entry) {
	v.a.post(func() { v.lines = append(v.lines, runLine{lv: e.Level, msg: e.Msg, at: e.Time}) })
}

func (v *runView) start() {
	a, t, mode, save := v.a, v.t, v.mode, v.save
	v.started = time.Now()
	info := func(format string, args ...any) {
		v.add(logx.Entry{Time: time.Now(), Level: logx.Info, Msg: fmt.Sprintf(format, args...)})
	}
	a.async(func() func() {
		var res core.ApplyResult
		var errs []string
		switch mode {
		case runApply:
			if save {
				cfg, err := a.b.LoadConfig()
				if err == nil {
					cfg.Upsert(t)
					err = a.b.SaveConfig(cfg)
				}
				if err != nil {
					errs = append(errs, "no se pudo guardar la configuración: "+err.Error())
				} else {
					info("✓ configuración guardada")
				}
			}
			res = a.b.Apply(t, false, v.add)
			if err := a.b.NotifyService(); err == nil && save {
				info("✓ el servicio vigilará esta app a partir de ahora")
			}
		case runDry:
			res = a.b.Apply(t, true, v.add)
		case runUninstall:
			res = a.b.Apply(t, false, v.add)
		case runUnblock:
			errs = a.b.Unblock(t, v.add)
			cfg, err := a.b.LoadConfig()
			if err == nil && cfg.Remove(t.ID) {
				err = a.b.SaveConfig(cfg)
			}
			if err != nil {
				errs = append(errs, err.Error())
			} else {
				info("✓ eliminada de la lista de apps vigiladas")
			}
			_ = a.b.NotifyService()
		}
		svc := a.b.ServiceStatus()
		return func() {
			v.done, v.res, v.errs, v.svc = true, res, errs, svc
			v.ended = time.Now()
			if len(errs) > 0 || len(res.Errors) > 0 || len(res.Remaining) > 0 {
				v.logOpen = true
			}
			a.refreshGlobal()
			v.notify()
		}
	})
}

func (v *runView) notify() {
	a := v.a
	r := v.res
	switch {
	case v.mode == runDry:
		a.toast(toastInfo, "Simulación terminada", "No se ha cambiado nada.")
	case len(v.errs) > 0 || len(r.Errors) > 0:
		a.toast(toastError, v.t.DisplayName+": terminado con errores", "Revisa los pasos marcados en rojo.")
	case len(r.Remaining) > 0:
		a.toast(toastWarn, v.t.DisplayName+": quedan restos", strings.Join(r.Remaining, "; "))
	case v.mode == runUninstall:
		msg := "No quedan rastros en el equipo."
		if r.Freed > 0 {
			msg = "No quedan rastros. Se han liberado " + inventory.HumanSize(r.Freed) + "."
		}
		a.toast(toastSuccess, v.t.DisplayName+" se ha desinstalado", msg)
	case v.mode == runUnblock:
		a.toast(toastSuccess, v.t.DisplayName+" desbloqueada", "")
	default:
		a.toast(toastSuccess, v.t.DisplayName+": hecho", fmt.Sprintf("%d procesos finalizados, %d elementos borrados.", len(r.Killed), len(r.Removed)))
	}
}

func (v *runView) Layout(gtx C) D {
	a := v.a
	if v.homeBtn.Clicked(gtx) {
		a.goRoot("home")
	}
	if v.targetsBtn.Clicked(gtx) {
		a.goRoot("targets")
	}
	if v.againBtn.Clicked(gtx) {
		if v.mode == runUninstall {
			a.goRoot("uninstall")
		} else {
			a.goRoot("block")
		}
	}
	if v.svcBtn.Clicked(gtx) && !v.installing {
		v.installing = true
		a.async(func() func() {
			out, err := a.b.ServiceAction("install")
			svc := a.b.ServiceStatus()
			return func() {
				v.installing, v.svc = false, svc
				if err != nil {
					a.toast(toastError, "No se pudo instalar el servicio", err.Error())
				} else {
					a.toast(toastSuccess, "Servicio instalado", firstLine(out))
				}
				a.refreshGlobal()
			}
		})
	}
	if v.logBtn.Clicked(gtx) {
		v.logOpen = !v.logOpen
	}
	items := []layout.Widget{v.head, gap(18), v.progress, gap(16)}
	if v.mode != runUnblock {
		items = append(items, v.stepCards, gap(16))
	}
	items = append(items, v.result, v.logPanel, v.buttons)
	return a.scrollPage(gtx, &v.page, items...)
}

// Fases de la ejecución, en el orden en que las recorre el pipeline.
type runPhase int

const (
	phPersist runPhase = iota
	phProcs
	phOfficial
	phCleanup
	phBlock
	phCheck
)

var phaseInfo = map[runPhase][2]string{
	phPersist:  {"Cortar persistencia", "Servicios, tareas e inicio automático"},
	phProcs:    {"Finalizar procesos", "Se cierran aunque se relancen"},
	phOfficial: {"Desinstalador oficial", "En modo silencioso"},
	phCleanup:  {"Limpieza forzada", "Carpetas, registro, firewall"},
	phBlock:    {"Bloquear", "Que no vuelva a abrirse"},
	phCheck:    {"Comprobación", "Que no quede nada"},
}

// cleanMsg quita la etiqueta "[Nombre] " y las marcas de resultado; dice si
// el paso salió bien (o se simuló) o falló.
func cleanMsg(msg string) (string, bool, bool) {
	if i := strings.Index(msg, "] "); strings.HasPrefix(msg, "[") && i > 0 && !strings.HasPrefix(msg, "[SIMULACIÓN]") {
		msg = msg[i+2:]
	}
	ok, bad := false, false
	switch {
	case strings.HasPrefix(msg, "✓ "):
		ok, msg = true, strings.TrimPrefix(msg, "✓ ")
	case strings.HasPrefix(msg, "✗ "):
		bad, msg = true, strings.TrimPrefix(msg, "✗ ")
	case strings.HasPrefix(msg, "[SIMULACIÓN] "):
		ok, msg = true, strings.TrimPrefix(msg, "[SIMULACIÓN] ")
	}
	return msg, ok, bad
}

// phaseOf clasifica un paso del registro (-1 si no es de ninguna fase).
func phaseOf(msg string) runPhase {
	m, _, _ := cleanMsg(msg)
	has := func(ss ...string) bool {
		for _, s := range ss {
			if strings.Contains(m, s) {
				return true
			}
		}
		return false
	}
	switch {
	case strings.HasPrefix(m, "terminado"), strings.HasPrefix(m, "simulación terminada"):
		return phCheck
	case strings.HasPrefix(m, "detener y deshabilitar el servicio"), strings.HasPrefix(m, "deshabilitar la tarea"), strings.HasPrefix(m, "quitar el inicio automático"):
		return phPersist
	case has("desinstalador oficial"):
		return phOfficial
	case has("bloquear la ejecución", "bloquear la carpeta", "bloqueo de carpeta"):
		return phBlock
	case has("eliminar el servicio", "eliminar la tarea", "paquete de la Store", "reaprovisione", "firewall", "borrar", "copia de seguridad del registro", "elementos en uso"):
		return phCleanup
	case has("finaliz", "no hay procesos", "enumerar procesos"):
		return phProcs
	}
	return -1
}

// phases son las fases que recorre esta ejecución.
func (v *runView) phases() []runPhase {
	t := v.t
	var ps []runPhase
	if t.Action.Removes() || t.CutPersistence {
		ps = append(ps, phPersist)
	}
	ps = append(ps, phProcs)
	if t.Action.Removes() {
		ps = append(ps, phOfficial, phCleanup)
	}
	if t.BlockIFEO || (t.Tombstone && t.Action.Removes()) {
		ps = append(ps, phBlock)
	}
	return append(ps, phCheck)
}

type phaseStat struct {
	ok, bad, lines int
}

// phaseStats cuenta los pasos de cada fase y devuelve la más avanzada vista.
func (v *runView) phaseStats() (map[runPhase]*phaseStat, runPhase) {
	st := map[runPhase]*phaseStat{}
	cur := runPhase(-1)
	for _, l := range v.lines {
		ph := phaseOf(l.msg)
		if ph < 0 {
			continue
		}
		s := st[ph]
		if s == nil {
			s = &phaseStat{}
			st[ph] = s
		}
		_, ok, bad := cleanMsg(l.msg)
		s.lines++
		if ok {
			s.ok++
		}
		if bad || (l.lv >= logx.Warn && ph != phCheck) {
			s.bad++
		}
		if ph > cur {
			cur = ph
		}
	}
	return st, cur
}

// outcome resume cómo va o cómo ha terminado: color, etiqueta e icono.
func (v *runView) outcome() (color.NRGBA, string, iconName) {
	r := v.res
	switch {
	case !v.done:
		return colAccent, "En curso", icClock
	case len(v.errs) > 0 || len(r.Errors) > 0:
		return colError, "Con errores", icAlert
	case len(r.Remaining) > 0:
		return colWarning, "Quedan restos", icAlert
	case len(r.Pending) > 0:
		return colWarning, "Reinicio pendiente", icRefresh
	case v.mode == runDry:
		return colInfo, "Sin cambios", icEye
	case v.mode == runUnblock:
		return colSuccess, "Desbloqueada", icCheck
	}
	return colSuccess, "Sin rastros", icCheck
}

// stepIndex es la posición (0…) de la fase más avanzada vista.
func (v *runView) stepIndex() int {
	_, cur := v.phaseStats()
	k := 0
	for i, p := range v.phases() {
		if p <= cur {
			k = i
		}
	}
	return k
}

func (v *runView) head(gtx C) D {
	a := v.a
	var title string
	switch {
	case v.mode == runDry && v.done:
		title = "Simulación de " + v.t.DisplayName
	case v.mode == runDry:
		title = "Simulando " + v.t.DisplayName
	case v.mode == runUnblock && v.done:
		title = v.t.DisplayName + ", desbloqueada"
	case v.mode == runUnblock:
		title = "Desbloqueando " + v.t.DisplayName
	case v.mode == runUninstall && v.done:
		title = v.t.DisplayName + ", desinstalado"
	case v.mode == runUninstall:
		title = "Desinstalando " + v.t.DisplayName
	case v.done:
		title = "Aplicado a " + v.t.DisplayName
	default:
		title = "Aplicando a " + v.t.DisplayName
	}
	col, chip, ic := v.outcome()
	sub := v.t.Action.Label()
	switch {
	case v.done:
		sub += fmt.Sprintf(" · %d pasos en %s", len(v.lines), v.ended.Sub(v.started).Round(100*time.Millisecond))
	case v.mode == runUnblock:
		sub += " · trabajando…"
	default:
		sub += fmt.Sprintf(" · paso %d de %d · no cierres AppGuard", v.stepIndex()+1, len(v.phases()))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := a.appIcon(gtx, v.t, 56)
			b := gtx.Dp(26)
			x, y := d.Size.X-b+gtx.Dp(7), d.Size.Y-b+gtx.Dp(7)
			paint.FillShape(gtx.Ops, colBg, clip.Ellipse{Min: image.Pt(x, y), Max: image.Pt(x+b, y+b)}.Op(gtx.Ops))
			in := gtx.Dp(3)
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: image.Pt(x+in, y+in), Max: image.Pt(x+b-in, y+b-in)}.Op(gtx.Ops))
			isz := gtx.Dp(12)
			off := op.Offset(image.Pt(x+(b-isz)/2, y+(b-isz)/2)).Push(gtx.Ops)
			drawIconWidth(gtx, ic, 12, colChrome, 3.2)
			off.Pop()
			return D{Size: image.Pt(d.Size.X+gtx.Dp(7), d.Size.Y+gtx.Dp(7))}
		}),
		layout.Rigid(spacer(16, 0)),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.Bold, lines: 1}, title)
				}),
				layout.Rigid(gap(2)),
				layout.Rigid(a.label(sub, sizeSmall, colMuted)),
			)
		}),
		layout.Rigid(spacer(12, 0)),
		layout.Rigid(func(gtx C) D {
			if !v.done {
				return a.spinner(gtx, 20, colAccent)
			}
			return a.chip(gtx, chip, col)
		}),
	)
}

func (v *runView) progress(gtx C) D {
	col, _, _ := v.outcome()
	switch {
	case v.done:
		return progressBarCol(gtx, 1, false, col)
	case v.mode == runUnblock:
		return progressBarCol(gtx, 0, true, colAccent)
	}
	return progressBarCol(gtx, (float32(v.stepIndex())+0.5)/float32(len(v.phases())), false, colAccent)
}

func (v *runView) stepCards(gtx C) D {
	a := v.a
	ps := v.phases()
	stats, cur := v.phaseStats()
	k := v.stepIndex()
	var ws []layout.Widget
	for i, ph := range ps {
		i, ph := i, ph
		st := stats[ph]
		if st == nil {
			st = &phaseStat{}
		}
		done := v.done || i < k
		running := !done && i == k
		state := "Pendiente"
		stateCol, dotBg, dotFg := colPlaceholder, color.NRGBA{}, colPlaceholder
		bg, border := colSurface, colBorder
		switch {
		case done && st.bad > 0:
			state, stateCol, dotBg, dotFg = "Con avisos", colWarning, colWarning, colChrome
		case done:
			state, stateCol, dotBg, dotFg = "Hecho", colSuccess, colSuccess, colChrome
		case running:
			state, stateCol, dotBg, dotFg = "En curso", colAccentText, alpha(colAccent, 0x30), colAccentText
			bg, border = alpha(colAccent, 0x14), colAccent
		}
		title, detail := phaseInfo[ph][0], phaseInfo[ph][1]
		switch {
		case ph == phCheck && v.done:
			_, detail, _ = v.outcome()
		case done && st.lines == 0:
			detail = "Nada que hacer"
		case (done || running) && st.lines > 0:
			n := st.ok
			if n == 0 {
				n = st.lines
			}
			detail = plural(n, "acción", "acciones")
			if v.mode == runDry {
				detail = plural(n, "acción prevista", "acciones previstas")
			}
			if st.bad > 0 {
				detail += fmt.Sprintf(" · %d con aviso", st.bad)
			}
		}
		_ = cur
		ws = append(ws, func(gtx C) D {
			return layout.Background{}.Layout(gtx,
				func(gtx C) D { return frame(gtx, bg, border, 12) },
				func(gtx C) D {
					return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										sz := gtx.Dp(24)
										r := image.Rect(0, 0, sz, sz)
										if dotBg.A > 0 {
											paint.FillShape(gtx.Ops, dotBg, clip.Ellipse(r).Op(gtx.Ops))
										} else {
											paint.FillShape(gtx.Ops, colBorderStrong, clip.Stroke{Path: clip.Ellipse(r).Path(gtx.Ops), Width: float32(max(1, gtx.Dp(1)))}.Op())
										}
										if done {
											isz := gtx.Dp(12)
											ic := icCheck
											if st.bad > 0 {
												ic = icShieldBang
											}
											off := op.Offset(image.Pt((sz-isz)/2, (sz-isz)/2)).Push(gtx.Ops)
											drawIconWidth(gtx, ic, 12, dotFg, 3.4)
											off.Pop()
										} else {
											lg := gtx
											lg.Constraints = layout.Exact(image.Pt(sz, sz))
											layout.Center.Layout(lg, func(gtx C) D {
												return a.text(gtx, textStyle{size: sizeSmall, color: dotFg, weight: font.Bold, lines: 1}, fmt.Sprint(i+1))
											})
										}
										return D{Size: image.Pt(sz, sz)}
									}),
									layout.Rigid(spacer(8, 0)),
									layout.Rigid(func(gtx C) D {
										return a.text(gtx, textStyle{size: sizeXS, color: stateCol, weight: font.SemiBold, lines: 1}, upper(state))
									}),
								)
							}),
							layout.Rigid(gap(10)),
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.SemiBold, lines: 1}, title)
							}),
							layout.Rigid(gap(2)),
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 1}, detail)
							}),
						)
					})
				})
		})
	}
	return grid(gtx, columns(gtx, 140, len(ws)), 10, 10, ws...)
}

// logPanel es el registro detallado, plegado salvo que haya algo que revisar.
func (v *runView) logPanel(gtx C) D {
	a := v.a
	open := v.logOpen
	return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D {
		return layout.Background{}.Layout(gtx,
			func(gtx C) D { return frame(gtx, colLog, colBorder, 12) },
			func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return v.logBtn.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							pointer.CursorPointer.Add(gtx.Ops)
							return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
								chev := icChevR
								if open {
									chev = icChevD
								}
								last := ""
								if n := len(v.lines); n > 0 && !open {
									_, _, last = lineStyle(v.lines[n-1])
								}
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(iconW(chev, 14, colPlaceholder)),
									layout.Rigid(spacer(10, 0)),
									layout.Rigid(a.bold("Registro detallado", sizeBody, colText)),
									layout.Rigid(spacer(14, 0)),
									layout.Flexed(1, func(gtx C) D {
										return a.text(gtx, textStyle{size: sizeSmall, color: colPlaceholder, mono: true, lines: 1}, last)
									}),
									layout.Rigid(spacer(12, 0)),
									layout.Rigid(a.label(plural(len(v.lines), "línea", "líneas"), sizeSmall, colPlaceholder)),
								)
							})
						})
					}),
					layout.Rigid(func(gtx C) D {
						if !open {
							return D{}
						}
						var rows []layout.FlexChild
						for _, l := range v.lines {
							l := l
							rows = append(rows, layout.Rigid(func(gtx C) D { return v.line(gtx, l) }))
						}
						return layout.Inset{Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
						})
					}),
				)
			})
	})
}

// lineStyle elige icono y color según el contenido del paso.
func lineStyle(l runLine) (iconName, colorName, string) {
	msg := l.msg
	if i := strings.Index(msg, "] "); strings.HasPrefix(msg, "[") && i > 0 && !strings.HasPrefix(msg, "[SIMULACIÓN]") {
		msg = msg[i+2:] // quita "[Nombre] "
	}
	switch {
	case strings.HasPrefix(msg, "✓ "):
		return icCheck, cnSuccess, strings.TrimPrefix(msg, "✓ ")
	case strings.HasPrefix(msg, "✗ "):
		return icX, cnError, strings.TrimPrefix(msg, "✗ ")
	case strings.HasPrefix(msg, "[SIMULACIÓN] "):
		return icEye, cnAccent, strings.TrimPrefix(msg, "[SIMULACIÓN] ")
	case l.lv >= logx.Error:
		return icX, cnError, msg
	case l.lv == logx.Warn:
		return icAlert, cnWarning, msg
	}
	return icChevR, cnMuted, msg
}

func (v *runView) line(gtx C, l runLine) D {
	a := v.a
	ic, col, msg := lineStyle(l)
	fg := colText
	if col == cnMuted {
		fg = colMuted
	}
	return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Start}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return layout.Inset{Top: 2}.Layout(gtx, iconW(ic, 13, col.c())) }),
			layout.Rigid(spacer(8, 0)),
			layout.Flexed(1, func(gtx C) D {
				return a.text(gtx, textStyle{size: sizeSmall, color: fg, mono: true}, msg)
			}),
		)
	})
}

func (v *runView) result(gtx C) D {
	a := v.a
	if !v.done {
		return D{}
	}
	r := v.res
	var items []layout.FlexChild
	add := func(w layout.Widget) {
		top := unit.Dp(8)
		if len(items) == 0 {
			top = 0
		}
		items = append(items, layout.Rigid(func(gtx C) D { return layout.Inset{Top: top}.Layout(gtx, w) }))
	}
	switch v.mode {
	case runDry:
		add(func(gtx C) D {
			return a.callout(gtx, colAccent, icEye, "Simulación terminada", "Esto es exactamente lo que se haría. No se ha cambiado nada.")
		})
	case runUnblock:
		if len(v.errs) == 0 {
			add(func(gtx C) D {
				return a.callout(gtx, colSuccess, icUnlock, "Desbloqueada", "Se han quitado los bloqueos y ya no se vigila. Puedes volver a instalarla si quieres.")
			})
		}
	default:
		col, _, ic := v.outcome()
		title := "Hecho: no quedan rastros"
		if v.mode == runUninstall {
			title = v.t.DisplayName + " se ha eliminado por completo"
		}
		switch {
		case len(r.Remaining) > 0:
			title = "Quedan restos"
		case len(r.Errors) > 0:
			title = "Terminado con avisos"
		case len(r.Pending) > 0:
			title = "Hecho: reinicia para terminar"
		}
		note := "El informe queda en Actividad → Informes."
		if len(r.Pending) > 0 {
			note = "Algunos archivos estaban en uso y se borrarán al reiniciar el equipo. " + note
		}
		if len(r.Remaining) > 0 {
			note = "Quedan: " + strings.Join(r.Remaining, "; ") + "\n" + note
		}
		freed, freedCol := "—", colText
		if r.Freed > 0 {
			freed, freedCol = inventory.HumanSize(r.Freed), colSuccess
		}
		metric := func(value, label string, c color.NRGBA) layout.Widget {
			return func(gtx C) D {
				return panel(gtx, alpha(colBg, 0xb0), colBorder, 10, 12, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.text(gtx, textStyle{size: unit.Sp(22), color: c, weight: font.Bold, lines: 1}, value)
						}),
						layout.Rigid(a.label(label, sizeSmall, colMuted)),
					)
				})
			}
		}
		add(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return tintedPanel(gtx, col, 14, 20, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(iconW(ic, 20, col)),
							layout.Rigid(spacer(10, 0)),
							layout.Flexed(1, a.bold(title, sizeLarge, colText)),
						)
					}),
					layout.Rigid(gap(16)),
					layout.Rigid(func(gtx C) D {
						return grid(gtx, columns(gtx, 140, 4), 10, 10,
							metric(freed, "liberados", freedCol),
							metric(fmt.Sprint(len(r.Killed)), "procesos finalizados", colText),
							metric(fmt.Sprint(len(r.Removed)), "elementos borrados", colText),
							metric(fmt.Sprint(len(r.Pending)), "pendientes de reinicio", colText),
						)
					}),
					layout.Rigid(gap(14)),
					layout.Rigid(a.para(note, sizeSmall, colMuted)),
				)
			})
		})
	}
	for _, e := range v.errs {
		e := e
		add(func(gtx C) D { return a.callout(gtx, colError, icX, "", e) })
	}
	if v.mode == runApply && v.svc == "no instalado" {
		add(func(gtx C) D {
			return a.callout(gtx, colWarning, icPower, "El servicio no está instalado",
				"Sin él, esta app no se vigila en segundo plano. Instálalo para que AppGuard actúe en cuanto reaparezca.")
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

func (v *runView) buttons(gtx C) D {
	a := v.a
	if !v.done {
		return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D {
			return a.button(gtx, &v.homeBtn, "Trabajando… no cierres AppGuard", btnOpts{disabled: true})
		})
	}
	return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D {
		var bs []layout.FlexChild
		if v.mode == runApply && v.svc == "no instalado" {
			bs = append(bs, layout.Rigid(func(gtx C) D {
				if v.installing {
					return a.spinner(gtx, 18, colAccent)
				}
				return a.button(gtx, &v.svcBtn, "Instalar el servicio", btnOpts{kind: btnPrimary, icon: icPower})
			}), layout.Rigid(spacer(8, 0)))
		}
		switch {
		case v.mode == runUninstall:
			bs = append(bs, layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.homeBtn, "Volver al inicio", btnOpts{kind: btnPrimary, icon: icHome})
			}), layout.Rigid(spacer(8, 0)), layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.againBtn, "Desinstalar otro programa", btnOpts{icon: icTrash})
			}))
		case v.mode != runDry:
			bs = append(bs, layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.targetsBtn, "Ver apps vigiladas", btnOpts{icon: icShield})
			}), layout.Rigid(spacer(8, 0)), layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.homeBtn, "Volver al inicio", btnOpts{kind: btnGhost, icon: icHome})
			}))
		default:
			bs = append(bs, layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.homeBtn, "Volver al inicio", btnOpts{kind: btnGhost, icon: icHome})
			}))
		}
		return layout.Flex{}.Layout(gtx, bs...)
	})
}
