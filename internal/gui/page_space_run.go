package gui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/space"
)

// spaceRunView ejecuta (o simula) un plan y muestra cada paso en directo.
type spaceRunView struct {
	a       *App
	s       *spaceSession
	plan    space.Plan
	dry     bool
	steps   []string
	stepOf  []int // índice de paso de cada elemento del plan
	cur     int   // elemento en curso (len(plan.Items) = terminado)
	lines   []runLine
	started time.Time
	ended   time.Time
	done    bool
	res     space.Result
	cancel  context.CancelFunc
	stopped bool

	stop, again, finish, apply, logBtn widget.Clickable
	logOpen                            bool
	list                               widget.List
}

func newSpaceRun(a *App, s *spaceSession, plan space.Plan, dry bool) *spaceRunView {
	v := &spaceRunView{a: a, s: s, plan: plan, dry: dry, steps: plan.Steps(), started: time.Now()}
	idx := map[string]int{}
	for i, n := range v.steps {
		idx[n] = i
	}
	for _, pi := range plan.Items {
		v.stepOf = append(v.stepOf, idx[space.StepName(pi)])
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	a.async(func() func() {
		res := a.b.CleanSpace(ctx, plan, dry, func(e logx.Entry) {
			a.post(func() { v.lines = append(v.lines, runLine{lv: e.Level, msg: e.Msg, at: e.Time}) })
		}, func(i int) {
			a.post(func() { v.cur = i })
		})
		return func() {
			cancel()
			v.done, v.res, v.ended = true, res, time.Now()
			v.cur = len(plan.Items)
			if len(res.Errors) > 0 || len(res.Skipped) > 0 {
				v.logOpen = true
			}
			if !dry {
				// El análisis anterior ya no refleja el disco.
				delete(a.spaceLast, plan.Volume.Root)
				a.refreshGlobal()
			}
			v.notify()
		}
	})
	return v
}

func (v *spaceRunView) Title() string {
	switch {
	case v.dry:
		return "Simulación"
	case v.done:
		return "Hecho"
	}
	return "Liberando"
}

func (v *spaceRunView) Busy() bool { return !v.done }

// Finished: una limpieza real terminada cierra el flujo; desde la simulación
// se vuelve a los resultados para liberar de verdad.
func (v *spaceRunView) Finished() bool { return v.done && !v.dry }

func (v *spaceRunView) notify() {
	a, r := v.a, v.res
	switch {
	case v.dry:
		a.toast(toastInfo, "Simulación terminada", "No se ha cambiado nada.")
	case len(r.Errors) > 0:
		a.toast(toastWarn, "Terminado con errores", plural(len(r.Errors), "elemento no se pudo liberar.", "elementos no se pudieron liberar."))
	case v.stopped:
		a.toast(toastWarn, "Cancelado", "Lo que ya estaba hecho se queda hecho; lo demás no se ha tocado.")
	default:
		a.toast(toastSuccess, "Espacio liberado", fmt.Sprintf("%s tiene %s más libres.", v.plan.Volume.Letter(), inventory.HumanSize(max(r.Freed, 0))))
	}
}

func (v *spaceRunView) Layout(gtx C) D {
	a := v.a
	if v.stop.Clicked(gtx) && !v.done {
		v.stopped = true
		v.cancel()
	}
	if v.logBtn.Clicked(gtx) {
		v.logOpen = !v.logOpen
	}
	if v.again.Clicked(gtx) && v.done {
		a.goRoot("space")
		a.push(newSpaceScan(a, v.plan.Volume, v.s.rep.Mode))
	}
	if v.finish.Clicked(gtx) && v.done {
		a.goRoot("space")
	}
	if v.apply.Clicked(gtx) && v.done && v.dry {
		a.pop()
	}
	items := []layout.Widget{v.head, v.progress, gap(16)}
	if v.done {
		items = append(items, v.result, gap(16))
	}
	items = append(items, v.stepList, v.logPanel, gap(18), v.buttons)
	return a.scrollPage(gtx, &v.list, items...)
}

func (v *spaceRunView) head(gtx C) D {
	a := v.a
	t := "Liberando espacio en " + v.plan.Volume.Letter()
	sub := plural(len(v.plan.Items), "elemento", "elementos") + " · antes de tocar cada uno se comprueba que sigue siendo seguro"
	if v.dry {
		t = "Simulación en " + v.plan.Volume.Letter()
		sub = "Se mide y se comprueba todo como si fuera de verdad, pero no se cambia nada."
	}
	if v.done {
		sub = "Terminado en " + v.ended.Sub(v.started).Round(time.Second).String()
		if !v.dry {
			t = "Espacio liberado en " + v.plan.Volume.Letter()
		}
	}
	return a.header(t, sub)(gtx)
}

func (v *spaceRunView) progress(gtx C) D {
	n := len(v.plan.Items)
	frac := float32(1)
	if n > 0 {
		frac = float32(v.cur) / float32(n)
	}
	col := colAccent
	switch {
	case v.done && len(v.res.Errors) > 0:
		col = colWarning
	case v.done:
		col = colSuccess
	}
	return progressBarCol(gtx, frac, false, col)
}

// stepState: 0 pendiente, 1 en curso, 2 hecho.
func (v *spaceRunView) stepState(si int) int {
	first, last := -1, -1
	for i, s := range v.stepOf {
		if s == si {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	switch {
	case v.done || v.cur > last:
		return 2
	case v.cur >= first:
		return 1
	}
	return 0
}

func (v *spaceRunView) stepResult(name string) (space.StepResult, bool) {
	for _, s := range v.res.Steps {
		if s.Name == name {
			return s, true
		}
	}
	return space.StepResult{}, false
}

func (v *spaceRunView) stepEstimate(si int) int64 {
	var n int64
	for i, pi := range v.plan.Items {
		if v.stepOf[i] == si {
			n += pi.Item.Bytes
		}
	}
	return n
}

func (v *spaceRunView) stepList(gtx C) D {
	a := v.a
	var rows []layout.FlexChild
	for i, name := range v.steps {
		st := v.stepState(i)
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
				r, has := v.stepResult(name)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						sz := gtx.Dp(18)
						gtx.Constraints = layout.Exact(image.Pt(sz, sz))
						switch {
						case st == 2 && has && r.Errors > 0:
							return layout.Center.Layout(gtx, iconW(icAlert, 15, colWarning))
						case st == 2:
							return layout.Center.Layout(gtx, iconW(icCheck, 15, colSuccess))
						case st == 1:
							return a.spinner(gtx, 16, colAccent)
						}
						return layout.Center.Layout(gtx, func(gtx C) D { return dot(gtx, colBorderStrong, 7) })
					}),
					layout.Rigid(spacer(12, 0)),
					layout.Flexed(1, func(gtx C) D {
						col := colMuted
						if st > 0 {
							col = colText
						}
						return a.text(gtx, textStyle{size: sizeBody, color: col, lines: 1}, name)
					}),
					layout.Rigid(func(gtx C) D {
						s := "≈ " + inventory.HumanSize(v.stepEstimate(i))
						if v.stepEstimate(i) == 0 {
							s = "—"
						}
						if v.done && has {
							s = inventory.HumanSize(r.Bytes)
							if r.Errors > 0 {
								s += " · " + plural(r.Errors, "aviso", "avisos")
							}
						}
						return a.label(s, sizeSmall, colMuted)(gtx)
					}),
				)
			})
		}))
		if i < len(v.steps)-1 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
		}
	}
	return listFrame(gtx, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
}

func (v *spaceRunView) result(gtx C) D {
	a := v.a
	r := v.res
	est := v.plan.Estimate
	var ws []layout.FlexChild
	add := func(w layout.Widget) {
		ws = append(ws, layout.Rigid(func(gtx C) D { return layout.Inset{Top: 8}.Layout(gtx, w) }))
	}
	ws = append(ws, layout.Rigid(func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		tone, big, cap := colSuccess, inventory.HumanSize(max(r.Freed, 0)), "LIBERADO DE VERDAD"
		sub := fmt.Sprintf("Medido con el espacio libre de %s antes y después. Se estimaban %s.", v.plan.Volume.Letter(), inventory.HumanSize(est.Now))
		if v.dry {
			tone, big, cap = colAccent, inventory.HumanSize(r.Counted-v.dockerHidden()), "SE LIBERARÍA"
			sub = fmt.Sprintf("Según lo medido ahora. Se estimaban %s en el análisis.", inventory.HumanSize(est.Now))
		}
		return tintedPanel(gtx, tone, 14, 20, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(a.label(cap, sizeXS, colPlaceholder)),
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, textStyle{size: unit.Sp(34), color: tone, weight: font.Bold, lines: 1}, big)
				}),
				layout.Rigid(a.label(sub, sizeSmall, colMuted)),
			)
		})
	}))
	if h := v.dockerHidden(); h > 0 && !v.compacts() {
		add(func(gtx C) D {
			return a.callout(gtx, colInfo, icDocker, inventory.HumanSize(h)+" liberados dentro de Docker",
				"No se notan en "+v.plan.Volume.Letter()+" hasta compactar el disco virtual de Docker (puedes marcarlo en un nuevo análisis).")
		})
	}
	if r.ToBin > 0 {
		verb := "han ido"
		if v.dry {
			verb = "irían"
		}
		add(func(gtx C) D {
			return a.callout(gtx, colWarning, icTrash, fmt.Sprintf("%s %s a la Papelera", inventory.HumanSize(r.ToBin), verb),
				"Puedes recuperarlos desde la Papelera. El espacio se libera cuando la vacíes.")
		})
	}
	if r.Moved > 0 {
		add(func(gtx C) D {
			return a.callout(gtx, colInfo, icMove, inventory.HumanSize(r.Moved)+" movidos a "+v.s.sel.Dest[:2],
				"Cada archivo se copió y se comprobó antes de borrar el original. Están en la carpeta «Movido desde "+strings.TrimSuffix(v.plan.Volume.Letter(), ":")+"».")
		})
	}
	if len(r.Pending) > 0 {
		add(func(gtx C) D {
			return a.callout(gtx, colInfo, icRefresh, plural(len(r.Pending), "elemento se terminará de borrar al reiniciar", "elementos se terminarán de borrar al reiniciar"), "")
		})
	}
	if len(r.Skipped) > 0 {
		add(func(gtx C) D {
			return a.callout(gtx, colMuted, icShield, plural(len(r.Skipped), "elemento no se ha tocado", "elementos no se han tocado"),
				firstN(r.Skipped, 4))
		})
	}
	if len(r.Errors) > 0 {
		add(func(gtx C) D {
			return a.callout(gtx, colError, icAlert, plural(len(r.Errors), "error", "errores"), firstN(r.Errors, 4))
		})
	}
	if v.dry {
		add(func(gtx C) D {
			return a.callout(gtx, colAccent, icEye, "No se ha cambiado nada", "Esto es lo que se haría. Vuelve a los resultados y pulsa Liberar para hacerlo.")
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ws...)
}

// dockerHidden es lo borrado dentro de Docker que no baja el disco por sí
// solo (si el disco de Docker es disperso, sí se nota).
func (v *spaceRunView) dockerHidden() int64 {
	if v.s.rep.DockerSparse {
		return 0
	}
	return v.res.InDocker
}

func (v *spaceRunView) compacts() bool {
	for _, pi := range v.plan.Items {
		if pi.Category == space.CatDockerCmp {
			return true
		}
	}
	return false
}

func firstN(xs []string, n int) string {
	if len(xs) <= n {
		return strings.Join(xs, "\n")
	}
	return strings.Join(xs[:n], "\n") + fmt.Sprintf("\n… y %d más (en el registro)", len(xs)-n)
}

func (v *spaceRunView) logPanel(gtx C) D {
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
							rows = append(rows, layout.Rigid(func(gtx C) D { return logLine(a, gtx, l) }))
						}
						return layout.Inset{Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
						})
					}),
				)
			})
	})
}

// logLine dibuja una línea del registro (como en la ejecución de reglas).
func logLine(a *App, gtx C, l runLine) D {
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

func (v *spaceRunView) buttons(gtx C) D {
	a := v.a
	if !v.done {
		label := "Cancelar"
		if v.stopped {
			label = "Cancelando…"
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.stop, label, btnOpts{icon: icX, disabled: v.stopped})
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, a.label("Se detiene al terminar el elemento en curso: nada se queda a medio borrar (lo que se esté copiando se descarta).", sizeSmall, colPlaceholder)),
		)
	}
	if v.dry {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.apply, "Volver a los resultados", btnOpts{kind: btnPrimary, icon: icArrowL})
			}),
		)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.button(gtx, &v.finish, "Terminar", btnOpts{kind: btnPrimary, icon: icCheck}) }),
		layout.Rigid(spacer(8, 0)),
		layout.Rigid(func(gtx C) D { return a.button(gtx, &v.again, "Volver a analizar", btnOpts{icon: icRefresh}) }),
	)
}
