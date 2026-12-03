package gui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/config"
	"appguard/internal/events"
)

// targetsView lista las apps vigiladas con un panel de detalle a la derecha.
type targetsView struct {
	a      *App
	loaded bool
	cfg    *config.Config
	st     *config.State
	evs    []events.Event
	err    string
	sel    string
	search widget.Editor
	list   widget.List
	detail widget.List
	rows   map[string]*widget.Clickable

	addBtn, applyBtn, dryBtn, editBtn, pauseBtn, unblockBtn widget.Clickable
}

func newTargets(a *App) *targetsView {
	v := &targetsView{a: a, rows: map[string]*widget.Clickable{}}
	v.search.SingleLine = true
	v.list.Axis = layout.Vertical
	v.detail.Axis = layout.Vertical
	return v
}

func (v *targetsView) Title() string { return "Apps vigiladas" }
func (v *targetsView) OnShow()       { v.load() }
func (v *targetsView) Reload()       { v.load() }

func (v *targetsView) load() {
	a := v.a
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if cfg != nil {
			a.icons.know(cfg.Targets...)
		}
		st := a.b.LoadState()
		evs, _ := a.b.RecentEvents(500)
		return func() {
			v.loaded = true
			v.evs = evs
			if err != nil {
				v.err = err.Error()
				return
			}
			v.err = ""
			v.cfg, v.st = cfg, st
			if v.sel == "" || cfg.Find(v.sel) == nil {
				v.sel = ""
				if ts := v.visible(); len(ts) > 0 {
					v.sel = ts[0].ID
				}
			}
		}
	})
}

func (v *targetsView) visible() []config.Target {
	if v.cfg == nil {
		return nil
	}
	q := fold(strings.TrimSpace(v.search.Text()))
	var out []config.Target
	for _, t := range v.cfg.Targets {
		if !t.Action.Watches() {
			continue
		}
		if q == "" || fuzzy(fold(t.DisplayName+" "+t.Publisher), q) {
			out = append(out, t)
		}
	}
	return out
}

func (v *targetsView) selected() *config.Target {
	if v.cfg == nil {
		return nil
	}
	return v.cfg.Find(v.sel)
}

func (v *targetsView) Layout(gtx C) D {
	a := v.a
	if !v.loaded {
		v.loaded = true
		v.load()
	}
	if v.addBtn.Clicked(gtx) {
		a.goPage("block")
	}
	for {
		ev, ok := v.search.Update(gtx)
		if !ok {
			break
		}
		_ = ev
	}
	ts := v.visible()
	for _, t := range ts {
		if c := v.rows[t.ID]; c != nil && c.Clicked(gtx) {
			v.sel = t.ID
		}
	}
	if t := v.selected(); t != nil {
		v.handleDetail(gtx, *t)
	}
	if v.cfg != nil && len(v.visible()) == 0 && strings.TrimSpace(v.search.Text()) == "" {
		return layout.UniformInset(28).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(a.header("Apps vigiladas", "Apps que AppGuard finaliza, desinstala o impide abrir.")),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle, Spacing: layout.SpaceAround}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									gtx.Constraints.Max.Y = gtx.Dp(180)
									return a.emptyState(gtx, icShield, "Todavía no vigilas ninguna app",
										"Elige una app intrusiva de tus programas instalados o de los procesos en ejecución, y AppGuard se encargará de ella.")
								}),
								layout.Rigid(gap(16)),
								layout.Rigid(func(gtx C) D {
									return a.button(gtx, &v.addBtn, "Bloquear una app", btnOpts{kind: btnPrimary, icon: icPlus})
								}),
							)
						}),
					)
				}),
			)
		})
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return v.listPane(gtx, ts) }),
		layout.Rigid(func(gtx C) D { return vline(gtx, colBorderSoft) }),
		layout.Flexed(1, v.detailPane),
	)
}

func (v *targetsView) listPane(gtx C, ts []config.Target) D {
	a := v.a
	w := gtx.Dp(320)
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 14, Left: 12, Right: 12, Bottom: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, a.bold(plural(len(ts), "app vigilada", "apps vigiladas"), sizeLarge, colText)),
							layout.Rigid(func(gtx C) D {
								return a.button(gtx, &v.addBtn, "Añadir", btnOpts{kind: btnPrimary, icon: icPlus, small: true})
							}),
						)
					}),
					layout.Rigid(gap(10)),
					layout.Rigid(func(gtx C) D { return a.input(gtx, &v.search, "Filtrar…", icSearch) }),
				)
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			if v.err != "" {
				return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
					return a.callout(gtx, colError, icAlert, "No se pudo leer la configuración", v.err)
				})
			}
			return material.List(a.th, &v.list).Layout(gtx, len(ts), func(gtx C, i int) D {
				t := ts[i]
				c := v.rows[t.ID]
				if c == nil {
					c = new(widget.Clickable)
					v.rows[t.ID] = c
				}
				return layout.Inset{Left: 10, Right: 10, Bottom: 4}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return rowClick(gtx, c, t.ID == v.sel, func(gtx C) D { return v.row(gtx, t) })
				})
			})
		}),
	)
}

func (v *targetsView) row(gtx C, t config.Target) D {
	a := v.a
	st := v.stateOf(t.ID)
	status := colSuccess
	if !t.Enabled {
		status = colPlaceholder
	} else if st != nil && (st.LastError != "" || len(st.LastEnforceNotes) > 0) {
		status = colWarning
	}
	return layout.Inset{Top: 9, Bottom: 9, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				d := a.appIcon(gtx, t, 36)
				// Punto de estado en la esquina, con un aro del color de fondo.
				ring, in := gtx.Dp(14), gtx.Dp(10)
				x, y := d.Size.X-ring+gtx.Dp(3), d.Size.Y-ring+gtx.Dp(3)
				paint.FillShape(gtx.Ops, colBg, clip.Ellipse{Min: image.Pt(x, y), Max: image.Pt(x+ring, y+ring)}.Op(gtx.Ops))
				o := (ring - in) / 2
				paint.FillShape(gtx.Ops, status, clip.Ellipse{Min: image.Pt(x+o, y+o), Max: image.Pt(x+o+in, y+o+in)}.Op(gtx.Ops))
				return d
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.Medium, lines: 1}, t.DisplayName)
					}),
					layout.Rigid(func(gtx C) D {
						s := actionShort(t.Action)
						if !t.Enabled {
							s = "En pausa · " + s
						}
						return a.text(gtx, textStyle{size: sizeSmall, color: colPlaceholder, lines: 1}, s)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				// Veces que ha actuado: procesos finalizados y aperturas impedidas.
				if st == nil || st.Kills+st.Blocked == 0 {
					return D{}
				}
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
					layout.Rigid(a.bold(fmt.Sprint(st.Kills+st.Blocked), sizeBody, colText)),
					layout.Rigid(a.label(ago(st.LastActivity()), sizeXS, colPlaceholder)),
				)
			}),
		)
	})
}

func actionShort(a config.Action) string {
	switch a {
	case config.ActionKill:
		return "Solo finalizar procesos"
	case config.ActionRemove:
		return "Desinstalar y bloquear"
	}
	return a.Label()
}

func (v *targetsView) stateOf(id string) *config.TargetState {
	if v.st == nil || v.st.Targets == nil {
		return nil
	}
	return v.st.Targets[id]
}

func (v *targetsView) handleDetail(gtx C, t config.Target) {
	a := v.a
	if v.applyBtn.Clicked(gtx) {
		a.push(newRun(a, t, runApply, false))
	}
	if v.dryBtn.Clicked(gtx) {
		a.push(newRun(a, t, runDry, false))
	}
	if v.editBtn.Clicked(gtx) {
		a.push(newReview(a, t, nil, reviewEdit))
	}
	if v.pauseBtn.Clicked(gtx) {
		v.setEnabled(t.ID, !t.Enabled)
	}
	if v.unblockBtn.Clicked(gtx) {
		a.confirm("¿Desbloquear "+t.DisplayName+"?",
			"Se quitan los bloqueos (IFEO y carpetas bloqueadas) y AppGuard deja de vigilarla. No se reinstala nada.",
			"Desbloquear y quitar", true, "", func(bool) {
				a.push(newRun(a, t, runUnblock, false))
			})
	}
}

func (v *targetsView) setEnabled(id string, on bool) {
	a := v.a
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if err == nil {
			if t := cfg.Find(id); t != nil {
				t.Enabled = on
				err = a.b.SaveConfig(cfg)
			}
		}
		if err == nil {
			_ = a.b.NotifyService()
		}
		return func() {
			if err != nil {
				a.toast(toastError, "No se pudo guardar", err.Error())
				return
			}
			if on {
				a.toast(toastSuccess, "Vigilancia reanudada", "")
			} else {
				a.toast(toastInfo, "Vigilancia en pausa", "AppGuard no actuará sobre esta app hasta que la reanudes.")
			}
			v.load()
			a.refreshGlobal()
		}
	})
}

func (v *targetsView) detailPane(gtx C) D {
	a := v.a
	t := v.selected()
	if t == nil {
		return a.emptyState(gtx, icShield, "Elige una app", "Selecciona una app de la lista para ver su estado y lo que AppGuard hace con ella.")
	}
	st := v.stateOf(t.ID)
	pause, pauseIc := "Pausar", icPause
	if !t.Enabled {
		pause, pauseIc = "Reanudar", icPlay
	}
	return a.scrollPage(gtx, &v.detail,
		func(gtx C) D {
			return layout.Inset{Bottom: 18}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.appIcon(gtx, *t, 54) }),
					layout.Rigid(spacer(16, 0)),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx C) D {
										gtx.Constraints.Min.X = 0
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx C) D {
												return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.Bold, lines: 1}, t.DisplayName)
											}),
											layout.Rigid(spacer(12, 0)),
											layout.Rigid(func(gtx C) D {
												if t.Enabled {
													return a.chip(gtx, "Vigilando", colSuccess)
												}
												return a.chip(gtx, "En pausa", colMuted)
											}),
										)
									}),
								)
							}),
							layout.Rigid(gap(3)),
							layout.Rigid(func(gtx C) D {
								parts := []string{}
								if p := strings.TrimSpace(t.Publisher); p != "" {
									parts = append(parts, p)
								}
								parts = append(parts, t.Action.Label())
								if !t.CreatedAt.IsZero() {
									parts = append(parts, "vigilada desde el "+t.CreatedAt.Format("02/01/2006"))
								}
								return a.label(strings.Join(parts, " · "), sizeSmall, colMuted)(gtx)
							}),
						)
					}),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.button(gtx, &v.applyBtn, "Aplicar ahora", btnOpts{kind: btnPrimary, icon: icZap})
				}),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(func(gtx C) D { return a.button(gtx, &v.dryBtn, "Simular", btnOpts{icon: icEye}) }),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(func(gtx C) D { return a.button(gtx, &v.editBtn, "Editar", btnOpts{icon: icEdit}) }),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(func(gtx C) D { return a.button(gtx, &v.pauseBtn, pause, btnOpts{icon: pauseIc}) }),
				layout.Flexed(1, fill),
				layout.Rigid(func(gtx C) D {
					return a.button(gtx, &v.unblockBtn, "Desbloquear…", btnOpts{kind: btnDanger, icon: icUnlock})
				}),
			)
		},
		gap(20),
		func(gtx C) D { return v.stateCards(gtx, t, st) },
		func(gtx C) D { return v.problems(gtx, st) },
		gap(16),
		func(gtx C) D { return v.contents(gtx, t) },
		gap(16),
		func(gtx C) D { return v.history(gtx, t) },
	)
}

func (v *targetsView) stateCards(gtx C, t *config.Target, st *config.TargetState) D {
	a := v.a
	if st == nil {
		st = &config.TargetState{}
	}
	now := time.Now()
	var mine []events.Event
	removed := 0
	var lastRemoved time.Time
	for _, e := range v.evs {
		if e.TargetID != t.ID {
			continue
		}
		mine = append(mine, e)
		if e.Kind == events.KindRemoved {
			removed += max(1, e.Count)
			lastRemoved = e.Time
		}
	}
	when := func(prefix string, t time.Time) string {
		if t.IsZero() {
			return "todavía nunca"
		}
		return prefix + " " + ago(t)
	}
	stat := func(label, value, sub string, col color.NRGBA, vals []int) layout.Widget {
		return func(gtx C) D {
			return card(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(a.label(label, sizeSmall, colMuted)),
					layout.Rigid(gap(4)),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: unit.Sp(22), color: colText, weight: font.Bold, lines: 1}, value)
					}),
					layout.Rigid(gap(4)),
					layout.Rigid(func(gtx C) D { return sparkLine(gtx, vals, col) }),
					layout.Rigid(gap(4)),
					layout.Rigid(a.label(sub, sizeXS, colPlaceholder)),
				)
			})
		}
	}
	return grid(gtx, columns(gtx, 150, 4), 10, 10,
		stat("Bloqueos al abrir", fmt.Sprint(st.Blocked), when("última", st.LastBlocked), colWarning, perDay(mine, events.KindBlocked, 14, now)),
		stat("Procesos finalizados", fmt.Sprint(st.Kills), when("detectada", st.LastActivity()), colAccent, perDay(mine, events.KindKill, 14, now)),
		stat("Intervenciones", fmt.Sprint(st.Enforcements), when("aplicada", st.LastEnforce), colInfo, make([]int, 14)),
		stat("Reinstalaciones", fmt.Sprint(removed), when("última", lastRemoved), colSuccess, perDay(mine, events.KindRemoved, 14, now)),
	)
}

// history son los últimos eventos de la app.
func (v *targetsView) history(gtx C, t *config.Target) D {
	a := v.a
	var mine []events.Event
	for i := len(v.evs) - 1; i >= 0 && len(mine) < 5; i-- {
		if v.evs[i].TargetID == t.ID {
			mine = append(mine, v.evs[i])
		}
	}
	return panel(gtx, colSurface, colBorder, 12, 0, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rows := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, a.bold("Historial", sizeBody, colText))
			}),
			layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
		}
		type step struct {
			title string
			at    time.Time
			col   color.NRGBA
		}
		var steps []step
		for _, e := range mine {
			kind, col := eventKind(e.Kind)
			title := kind + ": " + e.Body()
			if e.Kind == events.KindKill {
				title = e.Body()
			}
			steps = append(steps, step{title, e.Time, col})
		}
		if !t.CreatedAt.IsZero() {
			steps = append(steps, step{"Empezó a vigilarse", t.CreatedAt, colSuccess})
		}
		if len(steps) == 0 {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.UniformInset(16).Layout(gtx, a.label("Sin actividad todavía.", sizeBody, colMuted))
			}))
		}
		for i, st := range steps {
			st, last := st, i == len(steps)-1
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10, Left: 16, Right: 16, Bottom: 0}.Layout(gtx, func(gtx C) D {
					m := op.Record(gtx.Ops)
					d := layout.Inset{Left: 24, Bottom: 10}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.Medium, lines: 2}, st.title)
							}),
							layout.Rigid(a.label(ago(st.at), sizeSmall, colPlaceholder)),
						)
					})
					call := m.Stop()
					// Punto y línea de la cronología.
					dsz := gtx.Dp(10)
					top := gtx.Dp(5)
					paint.FillShape(gtx.Ops, st.col, clip.Ellipse{Min: image.Pt(0, top), Max: image.Pt(dsz, top+dsz)}.Op(gtx.Ops))
					if !last {
						lw := max(1, gtx.Dp(2))
						fillRect(gtx, colBorder, image.Rect(dsz/2-lw/2, top+dsz+gtx.Dp(4), dsz/2-lw/2+lw, d.Size.Y+gtx.Dp(10)), 0)
					}
					call.Add(gtx.Ops)
					return d
				})
			}))
		}
		rows = append(rows, layout.Rigid(gap(6)))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (v *targetsView) problems(gtx C, st *config.TargetState) D {
	a := v.a
	if st == nil {
		return D{}
	}
	var ws []layout.FlexChild
	if len(st.PendingReboot) > 0 {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colWarning, icRefresh, "Pendiente de reinicio",
					fmt.Sprintf("%d elementos estaban en uso y se borrarán al reiniciar el equipo.", len(st.PendingReboot)))
			})
		}))
	}
	if len(st.LastEnforceNotes) > 0 {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colWarning, icAlert, "Quedaron restos en la última aplicación", strings.Join(st.LastEnforceNotes, "\n"))
			})
		}))
	}
	if st.LastError != "" {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colError, icAlert, "Último error", st.LastError)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ws...)
}

func (v *targetsView) contents(gtx C, t *config.Target) D {
	a := v.a
	type item struct {
		ic    iconName
		label string
		n     int
		list  []string
	}
	var rules []string
	for _, r := range t.ProcessRules {
		rules = append(rules, r.String())
	}
	var runs []string
	for _, r := range t.RunEntries {
		runs = append(runs, r.Name)
	}
	var progs []string
	for _, u := range t.Uninstall {
		progs = append(progs, u.DisplayName)
	}
	var appx []string
	for _, x := range t.Appx {
		appx = append(appx, x.Name)
	}
	items := []item{
		{icCPU, "Reglas de procesos", len(rules), rules},
		{icPackage, "Programas instalados", len(progs), progs},
		{icFolder, "Carpetas", len(t.InstallDirs) + len(t.ExtraPaths), append(append([]string{}, t.InstallDirs...), t.ExtraPaths...)},
		{icKey, "Claves de registro", len(t.RegistryKeys), t.RegistryKeys},
		{icMonitor, "Servicios", len(t.Services), t.Services},
		{icClock, "Tareas programadas", len(t.ScheduledTasks), t.ScheduledTasks},
		{icZap, "Inicio automático", len(runs), runs},
		{icLayers, "Paquetes de la Store", len(appx), appx},
		{icBan, "Bloqueo por nombre (IFEO)", len(t.IFEONames), t.IFEONames},
	}
	total := 0
	for _, it := range items {
		total += it.n
	}
	return panel(gtx, colSurface, colBorder, 12, 0, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rows := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, a.bold("Qué vigila", sizeBody, colText)),
						layout.Rigid(a.label(plural(total, "elemento", "elementos"), sizeSmall, colPlaceholder)),
					)
				})
			}),
		}
		first := true
		for _, it := range items {
			if it.n == 0 {
				continue
			}
			it := it
			rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
			first = false
			rows = append(rows, layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							px := gtx.Dp(28)
							fillRect(gtx, colElevated, image.Rect(0, 0, px, px), gtx.Dp(7))
							off := op.Offset(image.Pt((px-gtx.Dp(15))/2, (px-gtx.Dp(15))/2)).Push(gtx.Ops)
							drawIcon(gtx, it.ic, 15, colMuted)
							off.Pop()
							return D{Size: image.Pt(px, px)}
						}),
						layout.Rigid(spacer(12, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.bold(it.label, sizeBody, colText)),
								layout.Rigid(gap(2)),
								layout.Rigid(func(gtx C) D {
									s := strings.Join(it.list, "  ·  ")
									return a.text(gtx, textStyle{size: sizeSmall, color: rgb(0xc9ccd1), lines: 2, mono: true}, s)
								}),
							)
						}),
						layout.Rigid(a.label(fmt.Sprint(it.n), sizeSmall, colMuted)),
					)
				})
			}))
		}
		if first {
			rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }), layout.Rigid(func(gtx C) D {
				return layout.UniformInset(16).Layout(gtx, a.label("Sin elementos.", sizeBody, colMuted))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}
