package gui

import (
	"fmt"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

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
}

func newRun(a *App, t config.Target, mode runMode, save bool) *runView {
	v := &runView{a: a, t: t, mode: mode, save: save}
	v.list.Axis = layout.Vertical
	v.list.ScrollToEnd = true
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
	return layout.Inset{Top: 24, Left: 28, Right: 28, Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(v.head),
			layout.Rigid(gap(14)),
			layout.Rigid(func(gtx C) D {
				if v.done {
					return D{}
				}
				return a.progressBar(gtx, 0, true)
			}),
			layout.Rigid(gap(10)),
			layout.Flexed(1, v.log),
			layout.Rigid(v.result),
		)
	})
}

func (v *runView) head(gtx C) D {
	a := v.a
	var title string
	switch v.mode {
	case runDry:
		title = "Simulación: " + v.t.DisplayName
	case runUnblock:
		title = "Desbloqueando " + v.t.DisplayName
	case runUninstall:
		title = "Desinstalando " + v.t.DisplayName
	default:
		title = "Aplicando a " + v.t.DisplayName
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			switch {
			case !v.done:
				return a.spinner(gtx, 22, colAccent)
			case len(v.errs) > 0 || len(v.res.Errors) > 0:
				return drawIcon(gtx, icAlert, 22, colError)
			case len(v.res.Remaining) > 0 || len(v.res.Pending) > 0:
				return drawIcon(gtx, icAlert, 22, colWarning)
			}
			return drawIcon(gtx, icCheck, 22, colSuccess)
		}),
		layout.Rigid(spacer(12, 0)),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeH2, color: colText, weight: font.SemiBold, lines: 1}, title)
				}),
				layout.Rigid(func(gtx C) D {
					s := v.t.Action.Label()
					if v.done {
						s += fmt.Sprintf(" · %d pasos en %s", len(v.lines), v.ended.Sub(v.started).Round(100*time.Millisecond))
					} else {
						s += " · trabajando…"
					}
					return a.label(s, sizeSmall, colMuted)(gtx)
				}),
			)
		}),
	)
}

func (v *runView) log(gtx C) D {
	a := v.a
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colLog, colBorderSoft, 8) },
		func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
				if len(v.lines) == 0 {
					return a.label("Preparando…", sizeSmall, colPlaceholder)(gtx)
				}
				return material.List(a.th, &v.list).Layout(gtx, len(v.lines), func(gtx C, i int) D {
					return v.line(gtx, v.lines[i])
				})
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
	var callout layout.Widget
	switch {
	case v.mode == runDry:
		callout = func(gtx C) D {
			return a.callout(gtx, colInfo, icEye, "Simulación terminada", "Esto es exactamente lo que se haría. No se ha cambiado nada.")
		}
	case v.mode == runUnblock:
		if len(v.errs) == 0 {
			callout = func(gtx C) D {
				return a.callout(gtx, colSuccess, icUnlock, "Desbloqueada", "Se han quitado los bloqueos y ya no se vigila. Puedes volver a instalarla si quieres.")
			}
		}
	default:
		sum := fmt.Sprintf("%s finalizados · %s borrados", plural(len(r.Killed), "proceso", "procesos"), plural(len(r.Removed), "elemento", "elementos"))
		if r.Freed > 0 {
			sum += " · " + inventory.HumanSize(r.Freed) + " liberados"
		}
		if len(r.Pending) > 0 {
			sum += fmt.Sprintf(" · %d pendientes de reinicio", len(r.Pending))
		}
		sum += "\nEl informe queda en Actividad → Informes."
		switch {
		case len(r.Remaining) > 0:
			callout = func(gtx C) D {
				return a.callout(gtx, colWarning, icAlert, "Quedan restos", sum+"\nQuedan: "+strings.Join(r.Remaining, "; "))
			}
		case len(r.Errors) > 0:
			callout = func(gtx C) D { return a.callout(gtx, colWarning, icAlert, "Terminado con avisos", sum) }
		default:
			title := "Hecho: no quedan rastros"
			if v.mode == runUninstall {
				title = v.t.DisplayName + " se ha eliminado por completo"
			}
			if len(r.Pending) > 0 {
				title = "Hecho: reinicia para terminar"
				sum += "\nAlgunos archivos estaban en uso y se borrarán al reiniciar el equipo."
			}
			callout = func(gtx C) D { return a.callout(gtx, colSuccess, icCheck, title, sum) }
		}
	}
	var items []layout.FlexChild
	if callout != nil {
		items = append(items, layout.Rigid(func(gtx C) D { return layout.Inset{Top: 12}.Layout(gtx, callout) }))
	}
	for _, e := range v.errs {
		e := e
		items = append(items, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colError, icX, "", e) })
		}))
	}
	if v.mode == runApply && v.svc == "no instalado" {
		items = append(items, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colWarning, icPower, "El servicio no está instalado",
					"Sin él, esta app no se vigila en segundo plano. Instálalo para que AppGuard actúe en cuanto reaparezca.")
			})
		}))
	}
	items = append(items, layout.Rigid(func(gtx C) D {
		return layout.Inset{Top: 14}.Layout(gtx, func(gtx C) D {
			var bs []layout.FlexChild
			if v.mode == runApply && v.svc == "no instalado" {
				bs = append(bs, layout.Rigid(func(gtx C) D {
					if v.installing {
						return a.spinner(gtx, 18, colAccent)
					}
					return a.button(gtx, &v.svcBtn, "Instalar el servicio", btnOpts{kind: btnPrimary, icon: icPower})
				}), layout.Rigid(spacer(8, 0)))
			}
			if v.mode == runUninstall {
				bs = append(bs, layout.Rigid(func(gtx C) D {
					return a.button(gtx, &v.againBtn, "Desinstalar otro programa", btnOpts{kind: btnPrimary, icon: icTrash})
				}))
			} else if v.mode != runDry {
				bs = append(bs, layout.Rigid(func(gtx C) D {
					return a.button(gtx, &v.targetsBtn, "Ver apps vigiladas", btnOpts{icon: icShield})
				}))
			}
			bs = append(bs, layout.Rigid(spacer(8, 0)), layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.homeBtn, "Volver al inicio", btnOpts{kind: btnGhost, icon: icHome})
			}))
			return layout.Flex{}.Layout(gtx, bs...)
		})
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}
