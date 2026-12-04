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
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/inventory"
	"appguard/internal/space"
)

type catWidgets struct {
	check, expand, open widget.Clickable
}

type spaceResultsView struct {
	a        *App
	s        *spaceSession
	list     widget.List
	tier     int
	tierBtns [4]widget.Clickable
	cats     map[string]*catWidgets
	expanded map[string]bool
	safeBtn  widget.Clickable
	noneBtn  widget.Clickable
	rescan   widget.Clickable
	compact  widget.Clickable
	binBtns  [2]widget.Clickable
	dryBtn   widget.Clickable
	goBtn    widget.Clickable
}

func newSpaceResults(a *App, s *spaceSession) *spaceResultsView {
	return &spaceResultsView{a: a, s: s, cats: map[string]*catWidgets{}, expanded: map[string]bool{}}
}

func (v *spaceResultsView) Title() string { return v.s.rep.Volume.Letter() }

func (v *spaceResultsView) cw(id string) *catWidgets {
	c := v.cats[id]
	if c == nil {
		c = new(catWidgets)
		v.cats[id] = c
	}
	return c
}

func selectable(c *space.Category) bool { return c.Blocked == "" && len(c.Items) > 0 }

// marked cuenta lo marcado de una categoría que se decide elemento a elemento.
func (s *spaceSession) marked(c *space.Category) (n int, b int64) {
	for _, it := range c.Items {
		if act, ok := s.sel.Items[it.ID]; ok && act != space.ActKeep {
			n++
			if act != space.ActUninstall {
				b += it.Bytes
			}
		}
	}
	return n, b
}

func (v *spaceResultsView) Layout(gtx C) D {
	a := v.a
	rep, sel := v.s.rep, &v.s.sel
	for i := range v.tierBtns {
		if v.tierBtns[i].Clicked(gtx) {
			v.tier = i
		}
	}
	for i := range rep.Categories {
		c := &rep.Categories[i]
		w := v.cw(c.ID)
		if w.check.Clicked(gtx) && selectable(c) && !c.PerItem {
			sel.Cats[c.ID] = !sel.Cats[c.ID]
		}
		if w.open.Clicked(gtx) && c.PerItem && len(c.Items) > 0 {
			a.push(newSpaceItems(a, v.s, c.ID))
		}
		if w.expand.Clicked(gtx) {
			v.expanded[c.ID] = !v.expanded[c.ID]
		}
	}
	if v.safeBtn.Clicked(gtx) {
		for i := range rep.Categories {
			c := &rep.Categories[i]
			if !c.PerItem && selectable(c) {
				sel.Cats[c.ID] = c.DefaultOn
			}
		}
	}
	if v.noneBtn.Clicked(gtx) {
		sel.Cats = map[string]bool{}
		sel.Items = map[string]space.Action{}
	}
	if v.compact.Clicked(gtx) {
		sel.Cats[space.CatDockerCmp] = true
	}
	if v.binBtns[0].Clicked(gtx) {
		sel.Recycle = true
	}
	if v.binBtns[1].Clicked(gtx) {
		sel.Recycle = false
	}
	if v.rescan.Clicked(gtx) {
		a.push(newSpaceScan(a, rep.Volume, rep.Mode))
	}
	est := rep.Estimate(*sel)
	if v.dryBtn.Clicked(gtx) && est.Any() {
		a.push(newSpaceRun(a, v.s, rep.BuildPlan(*sel), true))
	}
	if v.goBtn.Clicked(gtx) && est.Any() {
		v.confirm(est)
	}

	items := []layout.Widget{v.head, v.hero, gap(16)}
	for _, w := range rep.Warnings {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colWarning, icInfo, "", w) })
		})
	}
	items = append(items, v.toolbar, gap(14))
	for _, t := range []space.Tier{space.TierSafe, space.TierReview, space.TierDecide} {
		if v.tier != 0 && v.tier != int(t)+1 {
			continue
		}
		var cats []*space.Category
		for i := range rep.Categories {
			if rep.Categories[i].Tier == t {
				cats = append(cats, &rep.Categories[i])
			}
		}
		if len(cats) == 0 {
			continue
		}
		items = append(items, v.tierHead(t))
		for _, c := range cats {
			items = append(items, func(gtx C) D {
				return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return v.catRow(gtx, c) })
			})
		}
		items = append(items, gap(14))
	}
	if len(rep.Categories) == 0 {
		items = append(items, func(gtx C) D {
			return a.callout(gtx, colSuccess, icCheck, "No hay nada que limpiar", "No se ha encontrado nada que se pueda liberar en este disco.")
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D { return a.scrollPage(gtx, &v.list, items...) }),
		layout.Rigid(func(gtx C) D { return hline(gtx, colBorder) }),
		layout.Rigid(func(gtx C) D {
			d := v.footer(gtx, est)
			a.footerH = d.Size.Y
			return d
		}),
	)
}

func (v *spaceResultsView) head(gtx C) D {
	a := v.a
	rep := v.s.rep
	mode := "Análisis rápido"
	if rep.Mode == space.Full {
		mode = "Análisis completo"
	}
	sub := fmt.Sprintf("%s · %s · %s archivos revisados en %s", mode, ago(rep.Ended), groupInt(rep.Files),
		rep.Ended.Sub(rep.Started).Round(1e9))
	return a.header("Liberar espacio en "+rep.Volume.Letter(), sub,
		layout.Rigid(func(gtx C) D { return a.button(gtx, &v.rescan, "Volver a analizar", btnOpts{icon: icRefresh}) }))(gtx)
}

// groupInt escribe 1234567 como «1.234.567».
func groupInt(n int64) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hero es la estimación: lo que bajará el disco con lo marcado.
func (v *spaceResultsView) hero(gtx C) D {
	a := v.a
	rep, sel := v.s.rep, v.s.sel
	est := rep.Estimate(sel)
	vol := rep.Volume
	approx := false
	for i := range rep.Categories {
		c := &rep.Categories[i]
		if c.Precision != space.Exact && (sel.Cats[c.ID] || c.PerItem) {
			approx = true
		}
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return tintedPanel(gtx, colSuccess, 14, 20, func(gtx C) D {
		var lines []layout.FlexChild
		line := func(ic iconName, col, fg color.NRGBA, s string) {
			lines = append(lines, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return layout.Inset{Top: 1}.Layout(gtx, iconW(ic, 14, col)) }),
						layout.Rigid(spacer(8, 0)),
						layout.Flexed(1, func(gtx C) D { return a.text(gtx, textStyle{size: sizeSmall, color: fg}, s) }),
					)
				})
			}))
		}
		after := vol.Free + est.Now
		line(icDrive, colMuted, colMuted, fmt.Sprintf("%s pasará de %s a %s libres (de %s).", vol.Letter(), driveText(vol.Free), driveText(after), driveText(vol.Total)))
		if est.Bin > 0 {
			line(icTrash, colWarning, colMuted, fmt.Sprintf("Además, %s de tus archivos irán a la Papelera: no liberan espacio hasta que la vacíes (o elige «Definitivo» abajo).", inventory.HumanSize(est.Bin)))
		}
		if est.NoRoom > 0 {
			msg := "%d elementos tuyos (%s) no caben en la Papelera y se saltarán: vacíala antes o elige «Definitivo» abajo."
			if est.NoRoom == 1 {
				msg = "%d elemento tuyo (%s) no cabe en la Papelera y se saltará: vacíala antes o elige «Definitivo» abajo."
			}
			line(icAlert, colWarning, colMuted, fmt.Sprintf(msg, est.NoRoom, inventory.HumanSize(est.NoRoomBytes)))
		}
		if est.InDocker > 0 {
			line(icDocker, colWarning, colMuted, fmt.Sprintf("%s se borran dentro de Docker y no se notarán en %s hasta compactar su disco virtual.", inventory.HumanSize(est.InDocker), vol.Letter()))
		}
		if est.Unknown > 0 {
			line(icClock, colMuted, colMuted, "Más lo que libere la limpieza de componentes de Windows (se sabe al terminar).")
		}
		if est.Uninstall > 0 {
			line(icTrash, colMuted, colMuted, plural(est.Uninstall, "programa marcado para desinstalar: hazlo desde Desinstalar limpio.", "programas marcados para desinstalar: hazlo desde Desinstalar limpio."))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(a.label("CON LO MARCADO SE LIBERARÁN", sizeXS, colPlaceholder)),
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: unit.Sp(34), color: colSuccess, weight: font.Bold, lines: 1}, size(est.Now, approx))
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						if est.InDocker == 0 {
							return D{}
						}
						c := rep.Category(space.CatDockerCmp)
						if c == nil || !selectable(c) || sel.Cats[c.ID] {
							return D{}
						}
						return a.button(gtx, &v.compact, "Compactar también Docker", btnOpts{icon: icDocker})
					}),
				)
			}),
			layout.Rigid(gap(14)),
			layout.Rigid(func(gtx C) D { return v.diskBar(gtx, est) }),
			layout.Rigid(gap(8)),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(a.legend(colBorderStrong, "Ocupado")),
					layout.Rigid(spacer(16, 0)),
					layout.Rigid(a.legend(colSuccess, "Se libera")),
					layout.Rigid(spacer(16, 0)),
					layout.Rigid(a.legend(colWarning, "A la Papelera")),
					layout.Rigid(spacer(16, 0)),
					layout.Rigid(a.legend(colElevated, "Libre")),
				)
			}),
			layout.Rigid(gap(6)),
			layout.Rigid(func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) }),
		)
	})
}

// diskBar dibuja el disco: ocupado, lo que se libera, lo que va a la
// Papelera y lo libre.
func (v *spaceResultsView) diskBar(gtx C, est space.Estimate) D {
	vol := v.s.rep.Volume
	w, h := gtx.Constraints.Max.X, gtx.Dp(14)
	fillRect(gtx, colElevated, image.Rect(0, 0, w, h), gtx.Dp(4))
	if vol.Total <= 0 {
		return D{Size: image.Pt(w, h)}
	}
	px := func(n int64) int { return int(float64(w) * float64(n) / float64(vol.Total)) }
	used := vol.Used()
	now := min(est.Now, used)
	bin := min(est.Bin, used-now)
	x := 0
	seg := func(n int64, col color.NRGBA) {
		pw := px(n)
		if n > 0 && pw < gtx.Dp(2) {
			pw = gtx.Dp(2)
		}
		if pw > 0 {
			fillRect(gtx, col, image.Rect(x, 0, min(w, x+pw), h), 0)
		}
		x += pw
	}
	seg(used-now-bin, colBorderStrong)
	seg(bin, colWarning)
	seg(now, colSuccess)
	return D{Size: image.Pt(w, h)}
}

func (v *spaceResultsView) toolbar(gtx C) D {
	a := v.a
	rep := v.s.rep
	t := func(tr space.Tier) string { return tr.Name() + " · " + inventory.HumanSize(rep.TierBytes(tr)) }
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return a.segmented(gtx, v.tier, []segItem{
				{&v.tierBtns[0], "", "Todo"},
				{&v.tierBtns[1], "", t(space.TierSafe)},
				{&v.tierBtns[2], "", t(space.TierReview)},
				{&v.tierBtns[3], "", t(space.TierDecide)},
			})
		}),
		layout.Flexed(1, fill),
		layout.Rigid(func(gtx C) D {
			return a.button(gtx, &v.safeBtn, "Marcar lo recomendado", btnOpts{kind: btnGhost, icon: icCheck, small: true})
		}),
		layout.Rigid(spacer(6, 0)),
		layout.Rigid(func(gtx C) D {
			return a.button(gtx, &v.noneBtn, "Desmarcar todo", btnOpts{kind: btnGhost, icon: icX, small: true})
		}),
	)
}

var tierDesc = map[space.Tier]string{
	space.TierSafe:   "Se regenera solo o ya no sirve. Viene marcado.",
	space.TierReview: "Se recupera, pero cuesta una descarga o volver a instalar. Lee lo que pierdes antes de marcarlo.",
	space.TierDecide: "Son tus datos. AppGuard sugiere, pero nada viene marcado: decides tú, uno a uno.",
}

func (v *spaceResultsView) tierHead(t space.Tier) layout.Widget {
	a := v.a
	return func(gtx C) D {
		return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return dot(gtx, tierColor(t), 9) }),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(a.bold(t.Name(), sizeLarge, colText)),
				layout.Rigid(spacer(10, 0)),
				layout.Rigid(a.label(inventory.HumanSize(v.s.rep.TierBytes(t)), sizeBody, colMuted)),
				layout.Rigid(spacer(14, 0)),
				layout.Flexed(1, a.label(tierDesc[t], sizeSmall, colPlaceholder)),
			)
		})
	}
}

func (v *spaceResultsView) catRow(gtx C, c *space.Category) D {
	a := v.a
	s := v.s
	w := v.cw(c.ID)
	on := s.sel.Cats[c.ID]
	open := v.expanded[c.ID]
	blocked := !selectable(c)
	var n int
	var mb int64
	if c.PerItem {
		n, mb = s.marked(c)
		on = n > 0
	}
	border, bg := colBorder, colSurface
	if on {
		border = alpha(tierColor(c.Tier), 0x90)
	}
	sizeTxt := size(c.Bytes(), c.Precision == space.Approx)
	if c.Precision == space.Unknown {
		sizeTxt = "al terminar"
	}
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, bg, border, 12) },
		func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					main := func(gtx C) D {
						return layout.Inset{Top: 12, Bottom: 12, Left: 14, Right: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									if c.PerItem {
										return iconW(icChevR, 15, colMuted)(gtx)
									}
									if blocked {
										gtx = gtx.Disabled()
									}
									return a.checkboxBox(gtx, on, w.check.Hovered() && !blocked)
								}),
								layout.Rigid(spacer(12, 0)),
								layout.Rigid(iconTile(catIcon(c.Icon), tierColor(c.Tier), 30, 16)),
								layout.Rigid(spacer(12, 0)),
								layout.Flexed(1, func(gtx C) D {
									desc := c.Desc
									if c.Blocked != "" {
										desc = "No se puede ahora: " + c.Blocked + ". Ciérralo y vuelve a analizar."
									}
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx C) D {
											return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(a.bold(c.Title, sizeBody, colText)),
												layout.Rigid(func(gtx C) D {
													if c.Slow {
														return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return a.pill(gtx, "Lento", colMuted) })
													}
													if c.InDocker {
														return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return a.pill(gtx, "Dentro de Docker", colInfo) })
													}
													return D{}
												}),
											)
										}),
										layout.Rigid(func(gtx C) D {
											return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 2}, desc)
										}),
										layout.Rigid(func(gtx C) D {
											if c.Note == "" {
												return D{}
											}
											return layout.Inset{Top: 3}.Layout(gtx, func(gtx C) D {
												return a.text(gtx, textStyle{size: sizeSmall, color: colWarning, lines: 2}, c.Note)
											})
										}),
									)
								}),
								layout.Rigid(spacer(12, 0)),
								layout.Rigid(func(gtx C) D {
									return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
										layout.Rigid(func(gtx C) D {
											return a.text(gtx, textStyle{size: sizeLarge, color: colText, weight: font.SemiBold, lines: 1}, sizeTxt)
										}),
										layout.Rigid(func(gtx C) D {
											sub := plural(len(c.Items), "elemento", "elementos")
											if c.PerItem {
												sub = fmt.Sprintf("%d de %d marcados", n, len(c.Items))
												if n > 0 {
													sub += " · " + inventory.HumanSize(mb)
												}
											}
											return a.label(sub, sizeXS, colPlaceholder)(gtx)
										}),
									)
								}),
							)
						})
					}
					cl := &w.check
					if c.PerItem {
						cl = &w.open
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return cl.Layout(gtx, func(gtx C) D {
								d := main(gtx)
								if !blocked {
									pointer.CursorPointer.Add(gtx.Ops)
								}
								return d
							})
						}),
						layout.Rigid(func(gtx C) D {
							if c.PerItem || len(c.Items) == 0 {
								return layout.Inset{Right: 12}.Layout(gtx, spacer(28, 0))
							}
							ic := icChevR
							if open {
								ic = icChevD
							}
							return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
								return a.button(gtx, &w.expand, "", btnOpts{kind: btnGhost, icon: ic, small: true})
							})
						}),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if !open || c.PerItem {
						return D{}
					}
					return v.catItems(gtx, c)
				}),
			)
		})
}

// catItems es el detalle desplegado de una categoría.
func (v *spaceResultsView) catItems(gtx C, c *space.Category) D {
	a := v.a
	const show = 12
	var rows []layout.FlexChild
	for i, it := range c.Items {
		if i == show {
			rest := len(c.Items) - show
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, a.label(fmt.Sprintf("… y %d más", rest), sizeSmall, colPlaceholder))
			}))
			break
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
				main := it.Path
				if main == "" {
					main = it.Label
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(a.mono(main, colText, 1)),
							layout.Rigid(func(gtx C) D {
								if it.Detail == "" || it.Detail == main {
									return D{}
								}
								return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, lines: 1}, it.Detail)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						if it.Owner == "" {
							return D{}
						}
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return a.pill(gtx, it.Owner, colInfo) })
					}),
					layout.Rigid(func(gtx C) D {
						if it.TooBigForBin && it.Personal && v.s.sel.Recycle {
							return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return a.pill(gtx, "No cabe en la Papelera", colWarning) })
						}
						return D{}
					}),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(80)
						return layout.E.Layout(gtx, a.label(size(it.Bytes, c.Precision == space.Approx), sizeSmall, colMuted))
					}),
				)
			})
		}))
	}
	return layout.Inset{Left: 70, Right: 20, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
			layout.Rigid(gap(6)),
			layout.Rigid(func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) }),
		)
	})
}

func (v *spaceResultsView) footer(gtx C, est space.Estimate) D {
	a := v.a
	sel := v.s.sel
	paintBg(gtx, colSurface)
	label := "Liberar"
	if est.Now > 0 {
		label = "Liberar " + size(est.Now, true)
	}
	return layout.Inset{Top: 12, Bottom: 12, Left: 32, Right: 32}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				if !est.Any() {
					return a.label("Marca lo que quieras liberar.", sizeSmall, colMuted)(gtx)
				}
				return a.label(plural(est.Count, "elemento marcado", "elementos marcados"), sizeSmall, colMuted)(gtx)
			}),
			layout.Rigid(a.label("Tus archivos:", sizeSmall, colPlaceholder)),
			layout.Rigid(spacer(8, 0)),
			layout.Rigid(func(gtx C) D {
				i := 0
				if !sel.Recycle {
					i = 1
				}
				return a.segmented(gtx, i, []segItem{{&v.binBtns[0], icTrash, "A la Papelera"}, {&v.binBtns[1], icX, "Definitivo"}})
			}),
			layout.Rigid(spacer(16, 0)),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.dryBtn, "Simular", btnOpts{icon: icEye, disabled: !est.Any()})
			}),
			layout.Rigid(spacer(8, 0)),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.goBtn, label, btnOpts{kind: btnPrimary, icon: icTrash, disabled: !est.Any()})
			}),
		)
	})
}

// confirm resume lo que se va a hacer y pide confirmación.
func (v *spaceResultsView) confirm(est space.Estimate) {
	a := v.a
	rep, sel := v.s.rep, v.s.sel
	plan := rep.BuildPlan(sel)
	if len(plan.Items) == 0 {
		a.toast(toastInfo, "No hay nada que hacer", "Lo marcado solo son programas para desinstalar: hazlo desde Desinstalar limpio.")
		return
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("Se liberarán unos %s en %s.", inventory.HumanSize(est.Now), rep.Volume.Letter()))
	danger := false
	var personal, permanent int
	for _, it := range plan.Items {
		if it.Item.Personal && it.Action == space.ActDelete {
			personal++
			if !it.Recycle {
				permanent++
			}
		}
		switch it.Category {
		case space.CatWindowsOld, space.CatRestore, space.CatHibernate, space.CatDockerVols:
			danger = true
		}
	}
	if personal > 0 {
		if permanent == 0 {
			if toBin := personal - est.NoRoom; toBin > 0 {
				parts = append(parts, plural(toBin, "archivo o carpeta tuya irá a la Papelera: podrás recuperarlo.", "archivos o carpetas tuyas irán a la Papelera: podrás recuperarlos."))
			}
			if est.NoRoom > 0 {
				parts = append(parts, plural(est.NoRoom, "no cabe en la Papelera y se saltará (no se borra).", "no caben en la Papelera y se saltarán (no se borran)."))
			}
		} else {
			danger = true
			parts = append(parts, plural(permanent, "archivo o carpeta tuya se borrará definitivamente (elegiste «Definitivo»).",
				"archivos o carpetas tuyas se borrarán definitivamente (elegiste «Definitivo»)."))
		}
	}
	for _, it := range plan.Items {
		switch it.Category {
		case space.CatDockerCmp:
			parts = append(parts, "Docker Desktop se cerrará para compactar su disco y no se volverá a abrir solo.")
		case space.CatWindowsOld:
			parts = append(parts, "Ya no podrás volver a la versión anterior de Windows.")
		case space.CatRestore:
			parts = append(parts, "Se borrarán los puntos de restauración antiguos (se conserva el último).")
		case space.CatHibernate:
			parts = append(parts, "Se desactivarán la hibernación y el inicio rápido.")
		case space.CatComponents:
			parts = append(parts, "La limpieza de componentes de Windows puede tardar varios minutos.")
		}
	}
	parts = append(parts, "Antes de tocar cada cosa se vuelve a comprobar que es segura y que no ha cambiado desde el análisis.")
	a.confirm("¿Liberar espacio en "+rep.Volume.Letter()+"?", strings.Join(dedupe(parts), " "), "Liberar", danger, "", func(bool) {
		a.push(newSpaceRun(a, v.s, plan, false))
	})
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Decidir elemento a elemento

type itemWidgets struct {
	acts [5]widget.Clickable
}

type spaceItemsView struct {
	a       *App
	s       *spaceSession
	cat     string
	list    widget.List
	rows    map[string]*itemWidgets
	suggest widget.Clickable
	keepAll widget.Clickable
	dests   []widget.Clickable
}

func newSpaceItems(a *App, s *spaceSession, cat string) *spaceItemsView {
	v := &spaceItemsView{a: a, s: s, cat: cat, rows: map[string]*itemWidgets{}}
	v.list.Axis = layout.Vertical
	v.dests = make([]widget.Clickable, len(s.rep.Targets))
	return v
}

func (v *spaceItemsView) Title() string {
	if c := v.s.rep.Category(v.cat); c != nil {
		return c.Title
	}
	return "Elementos"
}

func (v *spaceItemsView) rw(id string) *itemWidgets {
	r := v.rows[id]
	if r == nil {
		r = new(itemWidgets)
		v.rows[id] = r
	}
	return r
}

// choices son las acciones que se pueden elegir para un elemento.
func choices(it space.Item) []space.Action {
	if len(it.Actions) == 1 && it.Actions[0] == space.ActUninstall {
		return []space.Action{space.ActKeep}
	}
	return append([]space.Action{space.ActKeep}, it.Actions...)
}

func (v *spaceItemsView) Layout(gtx C) D {
	a := v.a
	c := v.s.rep.Category(v.cat)
	if c == nil {
		return D{}
	}
	sel := &v.s.sel
	for _, it := range c.Items {
		r := v.rw(it.ID)
		for i, act := range choices(it) {
			if i < len(r.acts) && r.acts[i].Clicked(gtx) {
				if act == space.ActKeep {
					delete(sel.Items, it.ID)
				} else {
					sel.Items[it.ID] = act
				}
			}
		}
		if len(it.Actions) == 1 && it.Actions[0] == space.ActUninstall && r.acts[4].Clicked(gtx) {
			v.openUninstall(it.Program)
		}
	}
	if v.suggest.Clicked(gtx) {
		for _, it := range c.Items {
			if it.Suggest != "" && it.Suggest != space.ActKeep && it.Suggest != space.ActUninstall && contains(it.Actions, it.Suggest) {
				sel.Items[it.ID] = it.Suggest
			} else {
				delete(sel.Items, it.ID)
			}
		}
	}
	if v.keepAll.Clicked(gtx) {
		for _, it := range c.Items {
			delete(sel.Items, it.ID)
		}
	}
	for i := range v.dests {
		if v.dests[i].Clicked(gtx) {
			sel.Dest = v.s.rep.Targets[i].Root
		}
	}
	head := []layout.Widget{v.head, gap(14)}
	n := len(head) + len(c.Items)
	return material.List(a.th, &v.list).Layout(gtx, n, func(gtx C, i int) D {
		in := layout.Inset{Left: 28, Right: 28}
		if i == 0 {
			in.Top = 24
		}
		if i == n-1 {
			in.Bottom = 28
		}
		return in.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(1080))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			if i < len(head) {
				return head[i](gtx)
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return v.row(gtx, c, c.Items[i-len(head)]) })
		})
	})
}

func contains(as []space.Action, a space.Action) bool {
	for _, x := range as {
		if x == a {
			return true
		}
	}
	return false
}

func (v *spaceItemsView) openUninstall(name string) {
	a := v.a
	a.goRoot("uninstall")
	if sv, ok := a.section().top().(*sourceView); ok && sv.progs != nil {
		sv.progs.search.SetText(name)
	}
}

func (v *spaceItemsView) head(gtx C) D {
	a := v.a
	c := v.s.rep.Category(v.cat)
	n, b := v.s.marked(c)
	var ws []layout.FlexChild
	ws = append(ws, layout.Rigid(a.header(c.Title, c.Desc)))
	if c.Note != "" {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colWarning, icAlert, "", c.Note) })
		}))
	}
	if c.ID == space.CatDuplicates {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colAccent, icShield, "Siempre se conserva una copia",
					"Antes de borrar cada copia se comprueba otra vez, byte a byte, que es idéntica a la que se conserva y que esa sigue en su sitio.")
			})
		}))
	}
	if len(v.s.rep.Targets) > 0 && (c.ID == space.CatLarge || c.ID == space.CatIdle) {
		ws = append(ws, layout.Rigid(func(gtx C) D {
			var segs []segItem
			cur := 0
			for i, t := range v.s.rep.Targets {
				if t.Root == v.s.sel.Dest {
					cur = i
				}
				segs = append(segs, segItem{&v.dests[i], icDrive, t.Letter() + " (" + driveText(t.Free) + " libres)"})
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.label("Mover a:", sizeSmall, colMuted)),
					layout.Rigid(spacer(8, 0)),
					layout.Rigid(func(gtx C) D { return a.segmented(gtx, cur, segs) }),
					layout.Rigid(spacer(12, 0)),
					layout.Flexed(1, a.label("Se copia, se comprueba la copia y después se borra el original (en «Movido desde "+
						strings.TrimSuffix(v.s.rep.Volume.Letter(), ":")+"»).", sizeXS, colPlaceholder)),
				)
			})
		}))
	}
	ws = append(ws, layout.Rigid(func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				s := fmt.Sprintf("%d de %d marcados", n, len(c.Items))
				if b > 0 {
					s += " · " + inventory.HumanSize(b)
				}
				return a.label(s, sizeSmall, colMuted)(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.suggest, "Aplicar las sugerencias", btnOpts{icon: icCheck, small: true})
			}),
			layout.Rigid(spacer(6, 0)),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.keepAll, "Mantener todo", btnOpts{kind: btnGhost, icon: icX, small: true})
			}),
		)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ws...)
}

var actionIcon = map[space.Action]iconName{
	space.ActKeep: icShield, space.ActDelete: icTrash, space.ActMove: icMove, space.ActCompress: icArchive, space.ActUninstall: icTrash,
}

func (v *spaceItemsView) row(gtx C, c *space.Category, it space.Item) D {
	a := v.a
	sel := v.s.sel
	cur, ok := sel.Items[it.ID]
	if !ok {
		cur = space.ActKeep
	}
	r := v.rw(it.ID)
	border := colBorder
	if cur != space.ActKeep {
		border = alpha(colInfo, 0x90)
	}
	ic := icFile
	switch c.ID {
	case space.CatIdle:
		ic = icFolder
	case space.CatDuplicates:
		ic = icCopy
	case space.CatDockerVols:
		ic = icDocker
	}
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colSurface, border, 12) },
		func(gtx C) D {
			return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Start}.Layout(gtx,
							layout.Rigid(iconTile(ic, colInfo, 30, 16)),
							layout.Rigid(spacer(12, 0)),
							layout.Flexed(1, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Flexed(1, func(gtx C) D {
												return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.SemiBold, lines: 1}, it.Label)
											}),
											layout.Rigid(func(gtx C) D {
												if it.Owner == "" {
													return D{}
												}
												return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return a.pill(gtx, it.Owner, colInfo) })
											}),
										)
									}),
									layout.Rigid(func(gtx C) D {
										p := it.Path
										if p == "" {
											p = it.Detail
										}
										return a.mono(p, colPlaceholder, 1)(gtx)
									}),
									layout.Rigid(func(gtx C) D {
										var bits []string
										if !it.LastUsed.IsZero() {
											bits = append(bits, "Último cambio "+agoLong(it.LastUsed))
										}
										if it.Files > 1 {
											bits = append(bits, groupInt(int64(it.Files))+" archivos")
										}
										if c.ID == space.CatDuplicates && it.Detail != "" {
											bits = append(bits, it.Detail)
										}
										return layout.Inset{Top: 3}.Layout(gtx, a.label(strings.Join(bits, " · "), sizeXS, colMuted))
									}),
								)
							}),
							layout.Rigid(spacer(12, 0)),
							layout.Rigid(func(gtx C) D {
								if c.ID != space.CatIdle {
									return D{}
								}
								var vals []int
								for i := 11; i >= 0; i-- {
									vals = append(vals, int(it.Activity[i]))
								}
								return layout.Inset{Right: 12}.Layout(gtx, func(gtx C) D { return miniBars(gtx, vals, colInfo) })
							}),
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeLarge, color: colText, weight: font.SemiBold, lines: 1}, size(it.Bytes, c.Precision == space.Approx))
							}),
						)
					}),
					layout.Rigid(gap(10)),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 42}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									var segs []segItem
									idx := 0
									for i, act := range choices(it) {
										if i >= len(r.acts) {
											break
										}
										lbl := act.Label()
										switch act {
										case space.ActMove:
											if d := sel.Dest; d != "" {
												lbl = "Mover a " + d[:2]
											}
										case space.ActCompress:
											if it.Ratio > 0 {
												lbl = fmt.Sprintf("Comprimir (−%d %%)", int(it.Ratio*100+0.5))
											}
										}
										if act == cur {
											idx = i
										}
										segs = append(segs, segItem{&r.acts[i], actionIcon[act], lbl})
									}
									return a.segmented(gtx, idx, segs)
								}),
								layout.Rigid(func(gtx C) D {
									if len(it.Actions) == 1 && it.Actions[0] == space.ActUninstall {
										return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
											return a.button(gtx, &r.acts[4], "Abrir en Desinstalar limpio", btnOpts{icon: icTrash, small: true})
										})
									}
									return D{}
								}),
								layout.Rigid(spacer(12, 0)),
								layout.Flexed(1, func(gtx C) D {
									reason := it.Reason
									col := colMuted
									switch {
									case cur == space.ActDelete && it.Personal && sel.Recycle && it.TooBigForBin:
										reason, col = "No cabe en la Papelera: no se borrará (elige «Definitivo» abajo si de verdad quieres borrarlo).", colWarning
									case it.Suggest != "" && it.Suggest != space.ActKeep:
										reason = "Sugerencia: " + it.Suggest.Label() + " — " + reason
									}
									return a.text(gtx, textStyle{size: sizeXS, color: col, lines: 2}, reason)
								}),
							)
						})
					}),
				)
			})
		})
}

// agoLong describe una fecha lejana en días, meses o años.
func agoLong(t time.Time) string {
	days := int(time.Since(t).Hours() / 24)
	switch {
	case days < 1:
		return "hoy"
	case days < 2:
		return "ayer"
	case days < 45:
		return fmt.Sprintf("hace %d días", days)
	case days < 365:
		return fmt.Sprintf("hace %d meses", (days+15)/30)
	case days < 730:
		return "hace 1 año"
	}
	return fmt.Sprintf("hace %d años", days/365)
}
