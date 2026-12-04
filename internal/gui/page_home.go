package gui

import (
	"fmt"
	"image"
	"image/color"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/brand"
	"appguard/internal/catalog"
	"appguard/internal/config"
	"appguard/internal/events"
	"appguard/internal/history"
	"appguard/internal/inventory"
)

type homeView struct {
	a       *App
	list    widget.List
	loaded  bool
	cfg     *config.Config
	st      *config.State
	evs     []events.Event
	reports []history.Report
	blocked int
	now     time.Time

	actBlock, actUninstall, actCatalog, actSpace widget.Clickable
	svcInstall, svcStart, seeAll                 widget.Clickable
	rangeBtns                                    [2]widget.Clickable
	days                                         int
	busy                                         bool
	upd                                          updBanner
}

func newHome(a *App) *homeView { return &homeView{a: a, days: 30} }

func (v *homeView) Title() string { return "Inicio" }

func (v *homeView) OnShow() { v.load() }
func (v *homeView) Reload() { v.load() }

func (v *homeView) load() {
	a := v.a
	a.async(func() func() {
		cfg, _ := a.b.LoadConfig()
		if cfg != nil {
			a.icons.know(cfg.Targets...)
		}
		st := a.b.LoadState()
		evs, _ := a.b.RecentEvents(500)
		reps, _ := a.b.Reports(200)
		return func() {
			v.cfg, v.st, v.evs, v.reports, v.loaded = cfg, st, evs, reps, true
			v.now = time.Now()
			v.blocked = 0
			for _, e := range evs {
				if e.Kind == events.KindBlocked {
					v.blocked += max(1, e.Count)
				}
			}
		}
	})
}

func (v *homeView) serviceAction(action, done string) {
	a := v.a
	v.busy = true
	a.async(func() func() {
		out, err := a.b.ServiceAction(action)
		return func() {
			v.busy = false
			if err != nil {
				a.toast(toastError, "No se pudo completar la acción", err.Error())
			} else {
				a.toast(toastSuccess, done, firstLine(out))
			}
			a.refreshGlobal()
		}
	})
}

func (v *homeView) Layout(gtx C) D {
	a := v.a
	if !v.loaded {
		v.load()
		v.loaded = true
	}
	if v.actBlock.Clicked(gtx) {
		a.goPage("block")
	}
	if v.actUninstall.Clicked(gtx) {
		a.goPage("uninstall")
	}
	if v.actSpace.Clicked(gtx) {
		a.goPage("space")
	}
	if v.actCatalog.Clicked(gtx) {
		a.goRoot("block")
		if sv, ok := a.section().top().(*sourceView); ok {
			sv.tab = 3
		}
	}
	if v.seeAll.Clicked(gtx) {
		a.goPage("activity")
	}
	if v.svcInstall.Clicked(gtx) {
		v.serviceAction("install", "Servicio instalado")
	}
	if v.svcStart.Clicked(gtx) {
		v.serviceAction("start", "Servicio iniciado")
	}
	for i, d := range []int{7, 30} {
		if v.rangeBtns[i].Clicked(gtx) {
			v.days = d
		}
	}
	return a.scrollPage(gtx, &v.list,
		v.hero,
		gap(20),
		func(gtx C) D { return a.updateBanner(gtx, &v.upd) },
		v.stats,
		gap(16),
		v.middle,
		gap(16),
		v.recent,
	)
}

// heroState es lo que dice la portada según el estado del servicio.
type heroState struct {
	tone        colorName
	glyph       iconName
	title, chip string
	body, btn   string
	click       *widget.Clickable
}

func (v *homeView) heroState() heroState {
	a := v.a
	switch a.svc {
	case "en ejecución":
		body := "El servicio vigila " + plural(a.nTargets, "app", "apps") + " en segundo plano, también tras reiniciar. Si alguna vuelve a instalarse o a abrirse, AppGuard actúa al instante."
		if a.nTargets == 0 {
			body = "El servicio está en marcha, pero todavía no vigilas ninguna app. Elige una para que AppGuard se encargue de ella."
		}
		return heroState{tone: cnSuccess, glyph: icShieldOK, title: "Tu equipo está protegido", chip: "Vigilando", body: body}
	case "no instalado":
		return heroState{tone: cnError, glyph: icShieldBang, title: "El servicio de vigilancia no está instalado", chip: "Sin protección",
			body: "Sin él, las apps bloqueadas solo se tratan cuando lo pides tú. Instálalo para vigilarlas en segundo plano, también tras reiniciar.",
			btn:  "Instalar servicio", click: &v.svcInstall}
	case "detenido":
		return heroState{tone: cnWarning, glyph: icShieldPause, title: "El servicio de vigilancia está detenido", chip: "Detenido",
			body: "Las apps configuradas no se están vigilando ahora mismo.",
			btn:  "Iniciar servicio", click: &v.svcStart}
	case "…":
		return heroState{tone: cnMuted, glyph: icShieldOK, title: brand.Name, chip: "Comprobando…", body: brand.Tagline + "."}
	}
	return heroState{tone: cnWarning, glyph: icShieldBang, title: "Servicio de vigilancia: " + a.svc, chip: capitalize(a.svc),
		body: "El servicio no está en marcha ahora mismo. Revísalo en Ajustes."}
}

func (v *homeView) hero(gtx C) D {
	a := v.a
	hs := v.heroState()
	tone := hs.tone.c()
	var last time.Time
	if v.st != nil {
		for _, s := range v.st.Targets {
			if s.LastActivity().After(last) {
				last = s.LastActivity()
			}
		}
	}
	if n := len(v.evs); n > 0 && v.evs[n-1].Time.After(last) {
		last = v.evs[n-1].Time
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return tintedPanel(gtx, tone, 16, 26, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				box := gtx.Dp(84)
				fillRect(gtx, alpha(tone, 0x2a), image.Rect(0, 0, box, box), gtx.Dp(22))
				isz := gtx.Dp(50)
				off := op.Offset(image.Pt((box-isz)/2, (box-isz)/2)).Push(gtx.Ops)
				fillIcon(gtx, icShieldShape, 50, tone)
				drawIconWidth(gtx, hs.glyph, 50, colChrome, 2.4)
				off.Pop()
				return D{Size: image.Pt(box, box)}
			}),
			layout.Rigid(spacer(22, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								gtx.Constraints.Min.X = 0
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.Bold, lines: 1}, hs.title)
									}),
									layout.Rigid(spacer(12, 0)),
									layout.Rigid(func(gtx C) D { return a.chip(gtx, hs.chip, tone) }),
								)
							}),
						)
					}),
					layout.Rigid(spacer(0, 6)),
					layout.Rigid(a.para(hs.body, sizeBody, colMuted)),
					layout.Rigid(spacer(0, 10)),
					layout.Rigid(func(gtx C) D {
						meta := func(ic iconName, s string) layout.FlexChild {
							return layout.Rigid(func(gtx C) D {
								return layout.Inset{Right: 20}.Layout(gtx, func(gtx C) D {
									return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(iconW(ic, 13, colPlaceholder)),
										layout.Rigid(spacer(6, 0)),
										layout.Rigid(a.label(s, sizeSmall, colPlaceholder)),
									)
								})
							})
						}
						items := []layout.FlexChild{}
						if a.svc == "en ejecución" {
							items = append(items, meta(icZap, "Procesos nuevos: al instante (avisos del kernel)"))
						}
						items = append(items, meta(icClock, "Última actividad: "+ago(last)))
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				switch {
				case v.busy:
					return layout.Inset{Left: 20}.Layout(gtx, func(gtx C) D { return a.spinner(gtx, 20, colAccent) })
				case hs.click != nil:
					return layout.Inset{Left: 20}.Layout(gtx, func(gtx C) D {
						return a.button(gtx, hs.click, hs.btn, btnOpts{kind: btnPrimary, icon: icPower})
					})
				case a.svc == "en ejecución":
					return layout.Inset{Left: 20}.Layout(gtx, func(gtx C) D {
						return a.button(gtx, &v.actBlock, "Bloquear una app", btnOpts{kind: btnPrimary, icon: icPlus})
					})
				}
				return D{}
			}),
		)
	})
}

func (v *homeView) stats(gtx C) D {
	a := v.a
	kills, enforce, blocked := 0, 0, 0
	if v.st != nil {
		for _, s := range v.st.Targets {
			kills += s.Kills
			enforce += s.Enforcements
			blocked += s.Blocked
		}
	}
	blocked = max(blocked, v.blocked)
	nKill, nRemove := 0, 0
	if v.cfg != nil {
		for _, t := range v.cfg.Targets {
			switch {
			case !t.Action.Watches():
			case t.Action == config.ActionKill:
				nKill++
			default:
				nRemove++
			}
		}
	}
	var freed int64
	uninstalls, cleanups := 0, 0
	freedDays := make([]int, 12)
	today := startOfDay(v.now)
	for _, r := range v.reports {
		if r.Freed <= 0 {
			continue
		}
		freed += r.Freed
		if r.Action == "space" {
			cleanups++
		} else {
			uninstalls++
		}
		if d := int(today.Sub(startOfDay(r.Time)).Hours()/24 + 0.5); d >= 0 && d < len(freedDays) {
			freedDays[len(freedDays)-1-d] += int(r.Freed >> 20)
		}
	}
	killDays := perDay(v.evs, events.KindKill, 12, v.now)
	blockDays := perDay(v.evs, events.KindBlocked, 12, v.now)
	week := func(k events.Kind) string {
		n := sum(perDay(v.evs, k, 7, v.now))
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("+%d esta semana", n)
	}
	type kpi struct {
		label, value, sub, delta string
		col                      color.NRGBA
		bars                     []int
	}
	targetsSub := "ninguna todavía"
	if nKill+nRemove > 0 {
		targetsSub = fmt.Sprintf("%d solo finalizar · %d desinstalar", nKill, nRemove)
	}
	spaceSub := "sin desinstalaciones todavía"
	switch {
	case uninstalls > 0 && cleanups > 0:
		spaceSub = plural(uninstalls, "desinstalación", "desinstalaciones") + " · " + plural(cleanups, "limpieza", "limpiezas")
	case cleanups > 0:
		spaceSub = plural(cleanups, "limpieza de disco", "limpiezas de disco")
	case uninstalls > 0:
		spaceSub = plural(uninstalls, "desinstalación limpia", "desinstalaciones limpias")
	}
	ks := []kpi{
		{"Apps vigiladas", fmt.Sprint(a.nTargets), targetsSub, "", colAccent, nil},
		{"Procesos finalizados", fmt.Sprint(kills), plural(enforce, "intervención del servicio", "intervenciones del servicio"), week(events.KindKill), colAccent, killDays},
		{"Aperturas bloqueadas", fmt.Sprint(blocked), "Impedidas antes de arrancar", week(events.KindBlocked), colWarning, blockDays},
		{"Espacio liberado", inventory.HumanSize(freed), spaceSub, "", colSuccess, freedDays},
	}
	var ws []layout.Widget
	for _, k := range ks {
		k := k
		ws = append(ws, func(gtx C) D {
			return card(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, weight: font.Medium, lines: 1}, k.label)
					}),
					layout.Rigid(spacer(0, 8)),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.End}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: unit.Sp(26), color: colText, weight: font.Bold, lines: 1}, k.value)
							}),
							layout.Flexed(1, func(gtx C) D {
								if k.delta == "" {
									return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
								}
								return layout.Inset{Left: 8, Bottom: 5, Right: 8}.Layout(gtx, func(gtx C) D {
									return a.text(gtx, textStyle{size: sizeXS, color: colWarning, weight: font.SemiBold, lines: 1}, k.delta)
								})
							}),
							layout.Rigid(func(gtx C) D {
								if k.bars == nil {
									return D{}
								}
								return miniBars(gtx, k.bars, k.col)
							}),
						)
					}),
					layout.Rigid(spacer(0, 6)),
					layout.Rigid(a.label(k.sub, sizeSmall, colPlaceholder)),
				)
			})
		})
	}
	return grid(gtx, columns(gtx, 220, 4), 12, 12, ws...)
}

// middle es la fila con la gráfica de actividad y las acciones rápidas.
func (v *homeView) middle(gtx C) D {
	if gtx.Constraints.Max.X < gtx.Dp(820) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(v.chart),
			layout.Rigid(gap(16)),
			layout.Rigid(v.actions),
		)
	}
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1.8, v.chart),
		layout.Rigid(spacer(16, 0)),
		layout.Flexed(1, v.actions),
	)
}

func (v *homeView) chart(gtx C) D {
	a := v.a
	kills := perDay(v.evs, events.KindKill, v.days, v.now)
	blocks := perDay(v.evs, events.KindBlocked, v.days, v.now)
	sel := 1
	if v.days == 7 {
		sel = 0
	}
	return card(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, a.bold("Lo que ha hecho AppGuard", sizeLarge, colText)),
					layout.Rigid(func(gtx C) D {
						return a.segmented(gtx, sel, []segItem{{&v.rangeBtns[0], "", "7 días"}, {&v.rangeBtns[1], "", "30 días"}})
					}),
				)
			}),
			layout.Rigid(spacer(0, 8)),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.legend(colAccent, "Procesos finalizados")),
					layout.Rigid(spacer(16, 0)),
					layout.Rigid(a.legend(colWarning, "Aperturas bloqueadas")),
				)
			}),
			layout.Rigid(spacer(0, 16)),
			layout.Rigid(func(gtx C) D { return a.stackedBars(gtx, kills, blocks, 150) }),
			layout.Rigid(spacer(0, 6)),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 26}.Layout(gtx, func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						layout.Flexed(1, a.label(fmt.Sprintf("hace %d días", v.days), sizeXS, colPlaceholder)),
						layout.Rigid(a.label("hoy", sizeXS, colPlaceholder)),
					)
				})
			}),
		)
	})
}

func (v *homeView) actionCard(gtx C, c *widget.Clickable, ic iconName, col color.NRGBA, title, body string) D {
	a := v.a
	return c.Layout(gtx, func(gtx C) D {
		bg, border := colSurface, colBorder
		if c.Hovered() {
			bg, border = colHover, colBorderStrong
		}
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, border, 12)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconTile(ic, col, 40, 20)),
						layout.Rigid(spacer(14, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.bold(title, sizeBody, colText)),
								layout.Rigid(spacer(0, 2)),
								layout.Rigid(func(gtx C) D { return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 2}, body) }),
							)
						}),
						layout.Rigid(spacer(8, 0)),
						layout.Rigid(iconW(icChevR, 16, colPlaceholder)),
					)
				})
			})
	})
}

func (v *homeView) actions(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return v.actionCard(gtx, &v.actBlock, icBan, colError, "Bloquear una app",
				"Finaliza, desinstala a fondo y evita que vuelva.")
		}),
		layout.Rigid(gap(10)),
		layout.Rigid(func(gtx C) D {
			return v.actionCard(gtx, &v.actUninstall, icTrash, colAccent, "Desinstalar sin dejar rastro",
				"Programa, datos, registro y firewall, sin vigilarlo.")
		}),
		layout.Rigid(gap(10)),
		layout.Rigid(func(gtx C) D {
			return v.actionCard(gtx, &v.actSpace, icDrive, colSuccess, "Liberar espacio en disco",
				"Cachés, temporales, Docker y archivos pesados, con estimación.")
		}),
		layout.Rigid(gap(10)),
		layout.Rigid(func(gtx C) D {
			return v.actionCard(gtx, &v.actCatalog, icBook, colWarning, "Catálogo de apps intrusivas",
				plural(len(catalog.Entries), "app conocida", "apps conocidas")+", listas para bloquear.")
		}),
	)
}

func (v *homeView) recent(gtx C) D {
	a := v.a
	return panel(gtx, colSurface, colBorder, 12, 0, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		var rows []layout.FlexChild
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12, Bottom: 12, Left: 18, Right: 12}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, a.bold("Actividad reciente", sizeLarge, colText)),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &v.seeAll, "Ver todo", btnOpts{kind: btnGhost, small: true, icon: icChevR})
					}),
				)
			})
		}), layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
		var shown []events.Event
		for i := len(v.evs) - 1; i >= 0 && len(shown) < 6; i-- {
			if !v.evs[i].Kind.IsUpdate() {
				shown = append(shown, v.evs[i])
			}
		}
		if len(shown) == 0 {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 16, Bottom: 16, Left: 18, Right: 18}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icCheck, 16, colSuccess)),
						layout.Rigid(spacer(10, 0)),
						layout.Flexed(1, a.label("Todo tranquilo: el servicio no ha tenido que actuar todavía.", sizeBody, colMuted)),
					)
				})
			}))
		}
		for i, e := range shown {
			e := e
			if i > 0 {
				rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
			}
			rows = append(rows, layout.Rigid(func(gtx C) D { return a.eventRow(gtx, e) }))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// eventKind devuelve la etiqueta y el color de un tipo de evento.
func eventKind(k events.Kind) (string, color.NRGBA) {
	switch k {
	case events.KindKill:
		return "Finalizada", colAccent
	case events.KindBlocked:
		return "Bloqueada", colWarning
	case events.KindRemoved:
		return "Eliminada", colError
	}
	return "AppGuard", colInfo
}

// eventRow dibuja un evento del servicio en una fila.
func (a *App) eventRow(gtx C, e events.Event) D {
	kind, col := eventKind(e.Kind)
	name := e.Target
	if name == "" {
		name = brand.Name
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Top: 11, Bottom: 11, Left: 18, Right: 18}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.appIconByID(gtx, e.TargetID, name, 32) }),
			layout.Rigid(spacer(14, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.Medium, lines: 1}, e.Title())
					}),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 1}, e.Body())
					}),
				)
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Rigid(func(gtx C) D { return a.pill(gtx, kind, col) }),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(96)
				return layout.E.Layout(gtx, a.label(ago(e.Time), sizeSmall, colPlaceholder))
			}),
		)
	})
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func firstLine(s string) string {
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}
	return s
}
