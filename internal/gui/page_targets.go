package gui

import (
	"fmt"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/config"
)

// targetsView lista las apps vigiladas con un panel de detalle a la derecha.
type targetsView struct {
	a      *App
	loaded bool
	cfg    *config.Config
	st     *config.State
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
		st := a.b.LoadState()
		return func() {
			v.loaded = true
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
							layout.Flexed(1, a.bold(fmt.Sprintf("%d apps", len(ts)), sizeBody, colText)),
							layout.Rigid(func(gtx C) D {
								return a.button(gtx, &v.addBtn, "Añadir", btnOpts{icon: icPlus, small: true})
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
				return layout.Inset{Left: 6, Right: 6, Bottom: 2}.Layout(gtx, func(gtx C) D {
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
	return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return dot(gtx, status, 7) }),
			layout.Rigid(spacer(10, 0)),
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
						return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, lines: 1}, s)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				// Veces que ha actuado: procesos finalizados y aperturas impedidas.
				if st == nil || st.Kills+st.Blocked == 0 {
					return D{}
				}
				return a.label(fmt.Sprintf("%d", st.Kills+st.Blocked), sizeXS, colMuted)(gtx)
			}),
		)
	})
}

func actionShort(a config.Action) string {
	switch a {
	case config.ActionKill:
		return "Finalizar procesos"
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
			return layout.Inset{Bottom: 16}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeH2, color: colText, weight: font.SemiBold, lines: 1}, t.DisplayName)
							}),
							layout.Rigid(func(gtx C) D {
								if t.Enabled {
									return a.pill(gtx, "Activa", colSuccess)
								}
								return a.pill(gtx, "En pausa", colMuted)
							}),
						)
					}),
					layout.Rigid(gap(4)),
					layout.Rigid(a.label(strings.TrimSpace(t.Publisher+"  ·  "+t.Action.Label()), sizeSmall, colMuted)),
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
					return a.button(gtx, &v.unblockBtn, "Desbloquear", btnOpts{kind: btnDanger, icon: icUnlock})
				}),
			)
		},
		gap(20),
		func(gtx C) D { return v.stateCards(gtx, t, st) },
		func(gtx C) D { return v.problems(gtx, st) },
		gap(20),
		a.sectionTitle("Qué incluye"),
		func(gtx C) D { return v.contents(gtx, t) },
	)
}

func (v *targetsView) stateCards(gtx C, t *config.Target, st *config.TargetState) D {
	a := v.a
	if st == nil {
		st = &config.TargetState{}
	}
	stat := func(label, value string) layout.Widget {
		return func(gtx C) D {
			return card(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(a.label(label, sizeSmall, colMuted)),
					layout.Rigid(gap(6)),
					layout.Rigid(a.bold(value, sizeLarge, colText)),
				)
			})
		}
	}
	return grid(gtx, columns(gtx, 112, 5), 10, 10,
		stat("Bloqueos", fmt.Sprint(st.Blocked)),  // aperturas impedidas (IFEO)
		stat("Finalizados", fmt.Sprint(st.Kills)), // procesos cerrados
		stat("Intervenciones", fmt.Sprint(st.Enforcements)),
		stat("Detectada", ago(st.LastActivity())),
		stat("Aplicada", ago(st.LastEnforce)),
	)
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
	return panel(gtx, colSurface, colBorderSoft, 8, 4, func(gtx C) D {
		var rows []layout.FlexChild
		first := true
		for _, it := range items {
			if it.n == 0 {
				continue
			}
			it := it
			if !first {
				rows = append(rows, layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D { return hline(gtx, colBorderSoft) })
				}))
			}
			first = false
			rows = append(rows, layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						layout.Rigid(iconW(it.ic, 15, colMuted)),
						layout.Rigid(spacer(10, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.label(it.label, sizeBody, colText)),
								layout.Rigid(func(gtx C) D {
									s := strings.Join(it.list, "  ·  ")
									return a.text(gtx, textStyle{size: sizeSmall, color: colPlaceholder, lines: 2, mono: true}, s)
								}),
							)
						}),
						layout.Rigid(a.label(fmt.Sprint(it.n), sizeSmall, colMuted)),
					)
				})
			}))
		}
		if first {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.UniformInset(12).Layout(gtx, a.label("Sin elementos.", sizeBody, colMuted))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}
