package gui

import (
	"fmt"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/catalog"
	"appguard/internal/core"
)

// catalogPicker ofrece las apps intrusivas conocidas, marcando las que están
// en este equipo. Al elegir una se analiza igual que las demás y se muestra la
// revisión antes de actuar.
type catalogPicker struct {
	a       *App
	search  widget.Editor
	list    widget.List
	items   []*catItem
	found   map[string]catalog.Match
	loading bool
	started bool
	working *catItem
	refresh widget.Clickable
}

type catItem struct {
	e     catalog.Entry
	click widget.Clickable
}

func newCatalogPicker(a *App) *catalogPicker {
	p := &catalogPicker{a: a}
	p.search.SingleLine = true
	p.list.Axis = layout.Vertical
	for _, e := range catalog.Entries {
		p.items = append(p.items, &catItem{e: e})
	}
	return p
}

// load busca en el equipo cuáles de las apps del catálogo están presentes.
func (p *catalogPicker) load() {
	a := p.a
	p.started, p.loading = true, true
	a.async(func() func() {
		progs, _ := a.b.InstalledPrograms()
		groups, _ := a.b.ProcessGroups()
		found := catalog.Detect(progs, groups)
		return func() {
			p.loading = false
			p.found = found
		}
	})
}

// visible devuelve las entradas filtradas: primero las encontradas.
func (p *catalogPicker) visible() []*catItem {
	q := fold(strings.TrimSpace(p.search.Text()))
	var on, off []*catItem
	for _, it := range p.items {
		if q != "" && !fuzzy(fold(it.e.Name+" "+it.e.Publisher+" "+it.e.Why), q) {
			continue
		}
		if p.found[it.e.ID].Found() {
			on = append(on, it)
		} else {
			off = append(off, it)
		}
	}
	return append(on, off...)
}

func (p *catalogPicker) choose(it *catItem) {
	a := p.a
	p.working = it
	m := p.found[it.e.ID]
	a.async(func() func() {
		var prop core.Proposal
		var err error
		if len(m.Programs) > 0 {
			// Instalada: el análisis completo (desinstalador, carpetas,
			// registro...) más las reglas del catálogo.
			prop, err = a.b.FromProgram(m.Programs[0])
		} else {
			prop, err = a.b.FromRule(it.e.Rules[0], it.e.Name)
		}
		if err == nil {
			it.e.Apply(&prop.Target)
			if !m.Found() {
				prop.Warnings = append(prop.Warnings, "No está en este equipo ahora mismo: AppGuard la vigilará y la eliminará si aparece.")
			}
		}
		return func() {
			p.working = nil
			if err != nil {
				a.toast(toastError, "No se pudo analizar "+it.e.Name, err.Error())
				return
			}
			a.push(newReview(a, prop.Target, prop.Warnings, reviewBlock))
		}
	})
}

func (p *catalogPicker) Layout(gtx C) D {
	a := p.a
	if !p.started {
		p.load()
	}
	for {
		if _, ok := p.search.Update(gtx); !ok {
			break
		}
	}
	if p.refresh.Clicked(gtx) && !p.loading {
		p.load()
	}
	vis := p.visible()
	if p.working == nil {
		for _, it := range vis {
			if it.click.Clicked(gtx) {
				p.choose(it)
				break
			}
		}
	}
	nFound := 0
	for _, m := range p.found {
		if m.Found() {
			nFound++
		}
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D { return a.input(gtx, &p.search, "Buscar en el catálogo…", icSearch) }),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D {
							if p.loading {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return a.spinner(gtx, 14, colAccent) }),
									layout.Rigid(spacer(8, 0)),
									layout.Rigid(a.label("Buscando en el equipo…", sizeSmall, colMuted)),
								)
							}
							txt := fmt.Sprintf("%d conocidas · %d en este equipo", len(p.items), nFound)
							return a.label(txt, sizeSmall, colMuted)(gtx)
						}),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D {
							return a.button(gtx, &p.refresh, "", btnOpts{icon: icRefresh, disabled: p.loading})
						}),
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				return listFrame(gtx, func(gtx C) D {
					if len(vis) == 0 {
						return a.emptyState(gtx, icSearch, "Sin resultados", "Prueba con otra búsqueda.")
					}
					return material.List(a.th, &p.list).Layout(gtx, len(vis), func(gtx C, i int) D {
						it := vis[i]
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return rowClick(gtx, &it.click, it == p.working, func(gtx C) D { return p.row(gtx, it) })
					})
				})
			}),
		)
	})
}

func (p *catalogPicker) row(gtx C, it *catItem) D {
	a := p.a
	m := p.found[it.e.ID]
	return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(iconW(icBook, 16, colMuted)),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						name := it.e.Name
						if it.e.Publisher != "" {
							name += "  ·  " + it.e.Publisher
						}
						return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.Medium, lines: 1}, name)
					}),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, lines: 2}, it.e.Why)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				var cs []layout.FlexChild
				pill := func(s string, col color.NRGBA) {
					cs = append(cs, layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return a.pill(gtx, s, col) })
					}))
				}
				if len(m.Programs) > 0 {
					pill("instalada", colWarning)
				}
				if m.Procs > 0 {
					pill(plural(m.Procs, "proceso", "procesos"), colError)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, cs...)
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Rigid(func(gtx C) D {
				if it == p.working {
					return a.spinner(gtx, 16, colAccent)
				}
				return iconW(icChevR, 16, colPlaceholder)(gtx)
			}),
		)
	})
}
