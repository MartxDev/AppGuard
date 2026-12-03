package gui

import (
	"fmt"
	"image"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/events"
)

type homeView struct {
	a       *App
	list    widget.List
	loaded  bool
	cfg     *config.Config
	st      *config.State
	evs     []events.Event
	blocked int

	actBlock, actUninstall, actActivity widget.Clickable
	svcInstall, svcStart, seeAll        widget.Clickable
	busy                                bool
	upd                                 updBanner
}

func newHome(a *App) *homeView { return &homeView{a: a} }

func (v *homeView) Title() string { return "Inicio" }

func (v *homeView) OnShow() { v.load() }
func (v *homeView) Reload() { v.load() }

func (v *homeView) load() {
	a := v.a
	a.async(func() func() {
		cfg, _ := a.b.LoadConfig()
		st := a.b.LoadState()
		evs, _ := a.b.RecentEvents(200)
		return func() {
			v.cfg, v.st, v.evs, v.loaded = cfg, st, evs, true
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
	if v.actActivity.Clicked(gtx) || v.seeAll.Clicked(gtx) {
		a.goPage("activity")
	}
	if v.svcInstall.Clicked(gtx) {
		v.serviceAction("install", "Servicio instalado")
	}
	if v.svcStart.Clicked(gtx) {
		v.serviceAction("start", "Servicio iniciado")
	}
	return a.scrollPage(gtx, &v.list,
		v.hero,
		gap(20),
		func(gtx C) D { return a.updateBanner(gtx, &v.upd) },
		v.serviceBanner,
		v.stats,
		gap(28),
		a.sectionTitle("Acciones rápidas"),
		v.actions,
		gap(28),
		v.recent,
	)
}

func (v *homeView) hero(gtx C) D {
	a := v.a
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(logoW(52)),
		layout.Rigid(spacer(16, 0)),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.SemiBold, lines: 1}, brand.Name)
				}),
				layout.Rigid(spacer(0, 2)),
				layout.Rigid(a.label(brand.Tagline+".", sizeBody, colMuted)),
			)
		}),
	)
}

func (v *homeView) serviceBanner(gtx C) D {
	a := v.a
	var title, body, btn string
	var click *widget.Clickable
	switch a.svc {
	case "no instalado":
		title, body = "El servicio de vigilancia no está instalado", "Sin él, las apps bloqueadas solo se tratan cuando lo pides tú. Instálalo para vigilarlas en segundo plano, también tras reiniciar."
		btn, click = "Instalar servicio", &v.svcInstall
	case "detenido":
		title, body = "El servicio de vigilancia está detenido", "Las apps configuradas no se están vigilando ahora mismo."
		btn, click = "Iniciar servicio", &v.svcStart
	default:
		return D{}
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Background{}.Layout(gtx,
			func(gtx C) D { return frame(gtx, alpha(colWarning, 0x12), alpha(colWarning, 0x55), 8) },
			func(gtx C) D {
				return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icAlert, 18, colWarning)),
						layout.Rigid(spacer(12, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.bold(title, sizeBody, colText)),
								layout.Rigid(spacer(0, 2)),
								layout.Rigid(a.para(body, sizeSmall, colMuted)),
							)
						}),
						layout.Rigid(spacer(16, 0)),
						layout.Rigid(func(gtx C) D {
							if v.busy {
								return a.spinner(gtx, 18, colAccent)
							}
							return a.button(gtx, click, btn, btnOpts{kind: btnPrimary, icon: icPower})
						}),
					)
				})
			})
	})
}

func (v *homeView) stats(gtx C) D {
	a := v.a
	kills, enforce, blocked := 0, 0, 0
	var last time.Time
	if v.st != nil {
		for _, s := range v.st.Targets {
			kills += s.Kills
			enforce += s.Enforcements
			blocked += s.Blocked
			if s.LastActivity().After(last) {
				last = s.LastActivity()
			}
		}
	}
	if n := len(v.evs); n > 0 && v.evs[n-1].Time.After(last) {
		last = v.evs[n-1].Time
	}
	svc := svcColor(a.svc)
	stat := func(ic iconName, col colorName, value, label, sub string) layout.Widget {
		return func(gtx C) D {
			return card(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(iconW(ic, 15, col.c())),
							layout.Rigid(spacer(8, 0)),
							layout.Rigid(a.label(label, sizeSmall, colMuted)),
						)
					}),
					layout.Rigid(spacer(0, 10)),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeH2, color: colText, weight: font.SemiBold, lines: 1}, value)
					}),
					layout.Rigid(spacer(0, 2)),
					layout.Rigid(a.label(sub, sizeXS, colPlaceholder)),
				)
			})
		}
	}
	return grid(gtx, columns(gtx, 200, 4), 12, 12,
		stat(icPower, svc, capitalize(a.svc), "Vigilancia", "servicio de Windows"),
		stat(icShield, cnAccent, fmt.Sprint(a.nTargets), "Apps vigiladas", "bloqueadas o desinstaladas"),
		stat(icZap, cnWarning, fmt.Sprint(kills), "Procesos finalizados", fmt.Sprintf("%d intervenciones del servicio", enforce)),
		stat(icClock, cnMuted, ago(last), "Última actividad", plural(max(blocked, v.blocked), "apertura bloqueada", "aperturas bloqueadas")),
	)
}

func (v *homeView) actionCard(gtx C, c *widget.Clickable, ic iconName, col colorName, title, body string) D {
	a := v.a
	return c.Layout(gtx, func(gtx C) D {
		bg, border := colSurface, colBorderSoft
		if c.Hovered() {
			bg, border = colHover, colBorder
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, border, 8)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Background{}.Layout(gtx,
								func(gtx C) D { return frame(gtx, alpha(col.c(), 0x1e), alpha(col.c(), 0x40), 8) },
								func(gtx C) D { return layout.UniformInset(9).Layout(gtx, iconW(ic, 20, col.c())) })
						}),
						layout.Rigid(spacer(14, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.bold(title, sizeLarge, colText)),
								layout.Rigid(spacer(0, 4)),
								layout.Rigid(a.para(body, sizeSmall, colMuted)),
							)
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 4}.Layout(gtx, iconW(icChevR, 16, colPlaceholder))
						}),
					)
				})
			})
	})
}

func (v *homeView) actions(gtx C) D {
	return grid(gtx, columns(gtx, 300, 3), 12, 12,
		func(gtx C) D {
			return v.actionCard(gtx, &v.actBlock, icBan, cnError, "Bloquear una app",
				"Finaliza sus procesos aunque se relancen, la desinstala a fondo y evita que vuelva.")
		},
		func(gtx C) D {
			return v.actionCard(gtx, &v.actUninstall, icTrash, cnAccent, "Desinstalar sin dejar rastro",
				"Quita un programa por completo (archivos, registro, servicios, tareas) sin dejarlo vigilado.")
		},
		func(gtx C) D {
			return v.actionCard(gtx, &v.actActivity, icActivity, cnSuccess, "Ver la actividad",
				"Qué se ha detectado, finalizado, eliminado o impedido abrir, y cuándo.")
		},
	)
}

func (v *homeView) recent(gtx C) D {
	a := v.a
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, a.sectionTitle("Actividad reciente")),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
						return a.button(gtx, &v.seeAll, "Ver todo", btnOpts{kind: btnGhost, small: true, icon: icChevR})
					})
				}),
			)
		}),
		layout.Rigid(func(gtx C) D {
			if len(v.evs) == 0 {
				return card(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icCheck, 16, colSuccess)),
						layout.Rigid(spacer(10, 0)),
						layout.Flexed(1, a.label("Todo tranquilo: el servicio no ha tenido que actuar todavía.", sizeBody, colMuted)),
					)
				})
			}
			n := len(v.evs)
			shown := v.evs[max(0, n-6):]
			return panel(gtx, colSurface, colBorderSoft, 8, 4, func(gtx C) D {
				var rows []layout.FlexChild
				for i := len(shown) - 1; i >= 0; i-- {
					e := shown[i]
					if i != len(shown)-1 {
						rows = append(rows, layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D { return hline(gtx, colBorderSoft) })
						}))
					}
					rows = append(rows, layout.Rigid(func(gtx C) D { return a.eventRow(gtx, e) }))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		}),
	)
}

// eventRow dibuja un evento del servicio en una fila.
func (a *App) eventRow(gtx C, e events.Event) D {
	ic, col := icShield, colAccent
	switch e.Kind {
	case events.KindKill:
		ic, col = icZap, colWarning
	case events.KindBlocked:
		ic, col = icBan, colError
	case events.KindRemoved:
		ic, col = icTrash, colAccent
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Background{}.Layout(gtx,
					func(gtx C) D { return frame(gtx, alpha(col, 0x1c), color0, 6) },
					func(gtx C) D { return layout.UniformInset(6).Layout(gtx, iconW(ic, 14, col)) })
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(a.bold(e.Title(), sizeBody, colText)),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 1}, e.Body())
					}),
				)
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Rigid(a.label(ago(e.Time), sizeSmall, colPlaceholder)),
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

var _ = image.Point{}
var _ unit.Dp
