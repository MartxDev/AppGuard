package gui

import (
	"errors"
	"fmt"
	"image"
	"sort"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/inventory"
	"appguard/internal/safety"
)

type flowMode int

const (
	modeBlock flowMode = iota
	modeUninstall
)

// sourceView es la raíz de "Bloquear una app" y de "Desinstalar limpio".
type sourceView struct {
	a    *App
	mode flowMode
	tab  int
	tabs [4]widget.Clickable

	progs *programPicker
	procs *processPicker
	rule  *ruleForm
	cat   *catalogPicker
}

func newSource(a *App, mode flowMode) *sourceView {
	v := &sourceView{a: a, mode: mode}
	v.progs = newProgramPicker(a, mode)
	if mode == modeBlock {
		v.procs = newProcessPicker(a)
		v.rule = newRuleForm(a)
		v.cat = newCatalogPicker(a)
	}
	return v
}

func (v *sourceView) Title() string {
	if v.mode == modeUninstall {
		return "Desinstalar limpio"
	}
	return "Bloquear una app"
}

func (v *sourceView) OnShow() {
	if v.tab == 1 && v.procs != nil {
		v.procs.load()
	}
}

func (v *sourceView) Layout(gtx C) D {
	a := v.a
	for i := range v.tabs {
		if v.tabs[i].Clicked(gtx) && v.tab != i {
			v.tab = i
			if i == 1 && v.procs != nil && !v.procs.loaded {
				v.procs.load()
			}
		}
	}
	title, sub := "Bloquear una app", "Elige cómo identificarla. AppGuard propondrá todo lo que encuentre (procesos, carpetas, registro, servicios, tareas) para que lo revises antes de actuar."
	if v.mode == modeUninstall {
		title, sub = "Desinstalar sin dejar rastro", "Elige un programa. AppGuard ejecuta su desinstalador y después elimina todo lo que quede: carpetas, datos de usuario, registro, servicios, tareas, accesos directos y reglas del firewall. No lo deja vigilado."
	}
	return layout.Inset{Top: 24, Left: 28, Right: 28}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(a.header(title, sub)),
			layout.Rigid(func(gtx C) D {
				if v.mode == modeUninstall {
					return D{}
				}
				return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
					return a.segmented(gtx, v.tab, []segItem{
						{&v.tabs[0], icPackage, "Programas instalados"},
						{&v.tabs[1], icCPU, "Procesos en ejecución"},
						{&v.tabs[2], icCode, "Por patrón"},
						{&v.tabs[3], icBook, "Catálogo"},
					})
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				switch {
				case v.mode == modeBlock && v.tab == 1:
					return v.procs.Layout(gtx)
				case v.mode == modeBlock && v.tab == 2:
					return v.rule.Layout(gtx)
				case v.mode == modeBlock && v.tab == 3:
					return v.cat.Layout(gtx)
				}
				return v.progs.Layout(gtx)
			}),
		)
	})
}

type segItem struct {
	c     *widget.Clickable
	icon  iconName
	label string
}

// segmented es un selector de pestañas compacto.
func (a *App) segmented(gtx C, sel int, items []segItem) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colBg, colBorder, 8) },
		func(gtx C) D {
			return layout.UniformInset(3).Layout(gtx, func(gtx C) D {
				var cs []layout.FlexChild
				for i, it := range items {
					i, it := i, it
					cs = append(cs, layout.Rigid(func(gtx C) D {
						return it.c.Layout(gtx, func(gtx C) D {
							on := i == sel
							fg := colMuted
							if on || it.c.Hovered() {
								fg = colText
							}
							return layout.Background{}.Layout(gtx,
								func(gtx C) D {
									sz := gtx.Constraints.Min
									if on {
										fillRect(gtx, colBorder, image.Rectangle{Max: sz}, gtx.Dp(6))
									}
									pointer.CursorPointer.Add(gtx.Ops)
									return D{Size: sz}
								},
								func(gtx C) D {
									return layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
										if it.icon == "" {
											return a.text(gtx, textStyle{size: sizeBody, color: fg, weight: font.Medium, lines: 1}, it.label)
										}
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(iconW(it.icon, 14, fg)),
											layout.Rigid(spacer(7, 0)),
											layout.Rigid(func(gtx C) D {
												return a.text(gtx, textStyle{size: sizeBody, color: fg, weight: font.Medium, lines: 1}, it.label)
											}),
										)
									})
								})
						})
					}))
				}
				return layout.Flex{}.Layout(gtx, cs...)
			})
		})
}

// listFrame enmarca una lista desplazable.
func listFrame(gtx C, w layout.Widget) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colSurface, colBorder, 12) },
		func(gtx C) D { return layout.UniformInset(4).Layout(gtx, w) })
}

// ---------------------------------------------------------------------------
// Programas instalados y paquetes de la Store

type progItem struct {
	title, pub, ver, scope string
	tags                   []string
	prog                   *inventory.Program
	appx                   *inventory.Appx
	click                  widget.Clickable

	// Tamaño: el que declara el programa (EstimatedSize, como en
	// Configuración) o, si no lo declara, lo que ocupa su carpeta.
	dir    string
	size   int64 // bytes; 0 = desconocido
	sizing bool  // midiéndose
	approx bool  // medición incompleta: es un mínimo
}

// Filtros de tamaño (umbral en MB; 0 = todos).
var sizeFilters = []struct {
	label string
	mb    int64
}{{"Todos", 0}, {"> 100 MB", 100}, {"> 500 MB", 500}, {"> 1 GB", 1024}}

type programPicker struct {
	a       *App
	mode    flowMode
	search  widget.Editor
	list    widget.List
	items   []*progItem
	loading int
	appxErr string
	err     string
	started bool
	working *progItem
	refresh widget.Clickable

	bySize   bool
	sortBtns [2]widget.Clickable
	minSize  int
	sizeBtns [4]widget.Clickable
	sem      chan struct{} // mediciones de carpeta en paralelo (como mucho 3)
}

func newProgramPicker(a *App, mode flowMode) *programPicker {
	p := &programPicker{a: a, mode: mode, sem: make(chan struct{}, 3)}
	p.search.SingleLine = true
	p.list.Axis = layout.Vertical
	return p
}

// measure calcula en segundo plano el tamaño de los elementos que no lo
// declaran, midiendo su carpeta de instalación.
func (p *programPicker) measure(items []*progItem) {
	a := p.a
	for _, it := range items {
		if it.size > 0 || it.dir == "" {
			continue
		}
		it := it
		it.sizing = true
		a.async(func() func() {
			p.sem <- struct{}{}
			n, err := a.b.DirSize(it.dir)
			<-p.sem
			return func() {
				it.sizing = false
				if n > 0 && (err == nil || errors.Is(err, inventory.ErrSizeLimit)) {
					it.size, it.approx = n, err != nil
				}
			}
		})
	}
}

func isSelf(p inventory.Program) bool {
	return strings.EqualFold(p.DisplayName, brand.Name) && strings.EqualFold(p.Publisher, brand.Name)
}

func (p *programPicker) load() {
	a := p.a
	p.started = true
	p.loading = 2
	p.items, p.err, p.appxErr = nil, "", ""
	a.async(func() func() {
		ps, err := a.b.InstalledPrograms()
		return func() {
			p.loading--
			if err != nil {
				p.err = err.Error()
				return
			}
			var items []*progItem
			for i := range ps {
				pr := ps[i]
				if isSelf(pr) {
					continue // AppGuard no se ofrece a sí mismo
				}
				it := &progItem{title: pr.DisplayName, pub: pr.Publisher, ver: pr.Version, scope: pr.Scope, prog: &pr,
					dir: pr.InstallLocation, size: int64(pr.SizeKB) * 1024}
				if pr.Hidden {
					it.tags = append(it.tags, "oculto")
				}
				if pr.Entry.WindowsInstaller {
					it.tags = append(it.tags, "MSI")
				}
				items = append(items, it)
			}
			p.items = append(items, p.items...)
			p.measure(items)
		}
	})
	a.async(func() func() {
		as, err := a.b.AppxPackages()
		return func() {
			p.loading--
			if err != nil {
				p.appxErr = err.Error()
				return
			}
			var items []*progItem
			for i := range as {
				ax := as[i]
				it := &progItem{title: ax.Name, pub: ax.Publisher, ver: ax.Version, scope: "Store", appx: &ax, tags: []string{"Store"}, dir: ax.InstallLocation}
				if ax.NonRemovable {
					it.tags = append(it.tags, "del sistema")
				}
				items = append(items, it)
			}
			p.items = append(p.items, items...)
			p.measure(items)
		}
	})
}

func (p *programPicker) visible() []*progItem {
	return filterProgs(p.items, strings.TrimSpace(p.search.Text()), sizeFilters[p.minSize].mb<<20, p.bySize)
}

// filterProgs aplica la búsqueda y el tamaño mínimo y ordena por nombre o
// por tamaño (de mayor a menor; los de tamaño desconocido, al final).
func filterProgs(items []*progItem, query string, minBytes int64, bySize bool) []*progItem {
	q := fold(query)
	var out []*progItem
	for _, it := range items {
		if minBytes > 0 && it.size < minBytes {
			continue
		}
		if q == "" || fuzzy(fold(it.title+" "+it.pub+" "+strings.Join(it.tags, " ")), q) {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if bySize && out[i].size != out[j].size {
			return out[i].size > out[j].size
		}
		return fold(out[i].title) < fold(out[j].title)
	})
	return out
}

// sizeText es el tamaño que se muestra en la fila.
func (it *progItem) sizeText() string {
	switch {
	case it.size > 0 && it.approx:
		return "≥ " + inventory.HumanSize(it.size)
	case it.size > 0:
		return inventory.HumanSize(it.size)
	case it.sizing:
		return "midiendo…"
	}
	return "—"
}

func (p *programPicker) choose(it *progItem) {
	a := p.a
	p.working = it
	mode := p.mode
	a.async(func() func() {
		var prop core.Proposal
		var err error
		if it.prog != nil {
			prop, err = a.b.FromProgram(*it.prog)
		} else {
			prop, err = a.b.FromAppx(*it.appx)
		}
		return func() {
			p.working = nil
			if err != nil {
				a.toast(toastError, "No se pudo analizar "+it.title, err.Error())
				return
			}
			rm := reviewBlock
			if mode == modeUninstall {
				rm = reviewUninstall
			}
			a.push(newReview(a, prop.Target, prop.Warnings, rm))
		}
	})
}

func (p *programPicker) Layout(gtx C) D {
	a := p.a
	if !p.started {
		p.load()
	}
	for {
		if _, ok := p.search.Update(gtx); !ok {
			break
		}
	}
	if p.refresh.Clicked(gtx) && p.loading == 0 {
		p.load()
	}
	for i := range p.sortBtns {
		if p.sortBtns[i].Clicked(gtx) {
			p.bySize = i == 1
			p.list.Position.First, p.list.Position.Offset = 0, 0
		}
	}
	for i := range p.sizeBtns {
		if p.sizeBtns[i].Clicked(gtx) {
			p.minSize = i
			p.list.Position.First, p.list.Position.Offset = 0, 0
		}
	}
	vis := p.visible()
	var total int64
	measuring := 0
	for _, it := range vis {
		total += it.size
		if it.sizing {
			measuring++
		}
	}
	if p.working == nil {
		for _, it := range vis {
			if it.click.Clicked(gtx) {
				p.choose(it)
				break
			}
		}
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D { return a.input(gtx, &p.search, "Buscar por nombre, fabricante o etiqueta…", icSearch) }),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D {
							if p.loading > 0 {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return a.spinner(gtx, 14, colAccent) }),
									layout.Rigid(spacer(8, 0)),
									layout.Rigid(a.label("Cargando…", sizeSmall, colMuted)),
								)
							}
							txt := plural(len(vis), "elemento", "elementos")
							if total > 0 {
								txt += " · " + inventory.HumanSize(total)
							}
							return a.label(txt, sizeSmall, colMuted)(gtx)
						}),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D {
							return a.button(gtx, &p.refresh, "", btnOpts{icon: icRefresh, disabled: p.loading > 0})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				// Orden y filtro por tamaño.
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
					sizeItems := make([]segItem, len(sizeFilters))
					for i, f := range sizeFilters {
						sizeItems[i] = segItem{c: &p.sizeBtns[i], label: f.label}
					}
					sel := 0
					if p.bySize {
						sel = 1
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.label("Ordenar", sizeSmall, colPlaceholder)),
						layout.Rigid(spacer(8, 0)),
						layout.Rigid(func(gtx C) D {
							return a.segmented(gtx, sel, []segItem{
								{c: &p.sortBtns[0], icon: icList, label: "Nombre"},
								{c: &p.sortBtns[1], icon: icBars, label: "Tamaño"},
							})
						}),
						layout.Rigid(spacer(18, 0)),
						layout.Rigid(a.label("Tamaño", sizeSmall, colPlaceholder)),
						layout.Rigid(spacer(8, 0)),
						layout.Rigid(func(gtx C) D { return a.segmented(gtx, p.minSize, sizeItems) }),
						layout.Rigid(spacer(12, 0)),
						layout.Rigid(func(gtx C) D {
							if measuring == 0 {
								return D{}
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return a.spinner(gtx, 12, colMuted) }),
								layout.Rigid(spacer(6, 0)),
								layout.Rigid(a.label(fmt.Sprintf("Midiendo %d…", measuring), sizeXS, colPlaceholder)),
							)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if p.err == "" && p.appxErr == "" {
					return D{}
				}
				msg := p.err
				if msg == "" {
					msg = "No se pudieron leer los paquetes de la Store: " + p.appxErr
				}
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colWarning, icAlert, "", msg) })
			}),
			layout.Flexed(1, func(gtx C) D {
				return listFrame(gtx, func(gtx C) D {
					if len(vis) == 0 && p.loading == 0 {
						if p.minSize > 0 {
							return a.emptyState(gtx, icDrive, "Ningún programa ocupa tanto", "Prueba con un tamaño menor o con «Todos».")
						}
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

func (p *programPicker) row(gtx C, it *progItem) D {
	a := p.a
	ic := icPackage
	if it.appx != nil {
		ic = icLayers
	}
	return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.programIcon(gtx, it.prog, ic, 24) }),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.Medium, lines: 1}, it.title)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						s := strings.TrimSpace(strings.Join(nonEmpty(it.pub, it.ver, it.scope), "  ·  "))
						return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, lines: 1}, s)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				var cs []layout.FlexChild
				for _, t := range it.tags {
					t := t
					col := colMuted
					if t == "oculto" {
						col = colWarning
					}
					cs = append(cs, layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return a.pill(gtx, t, col) })
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, cs...)
			}),
			layout.Rigid(func(gtx C) D {
				// Tamaño, alineado a la derecha en una columna fija.
				col := colMuted
				switch {
				case it.size >= 1<<30:
					col = colText
				case it.size == 0:
					col = colPlaceholder
				}
				w := gtx.Dp(84)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return layout.E.Layout(gtx, func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeSmall, color: col, lines: 1}, it.sizeText())
				})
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

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Procesos en ejecución (selección múltiple)

type procItem struct {
	g     inventory.ProcGroup
	check widget.Bool
}

type processPicker struct {
	a       *App
	search  widget.Editor
	list    widget.List
	items   []*procItem
	loaded  bool
	loading bool
	err     string
	working bool
	refresh widget.Clickable
	next    widget.Clickable
	clear   widget.Clickable
}

func newProcessPicker(a *App) *processPicker {
	p := &processPicker{a: a}
	p.search.SingleLine = true
	p.list.Axis = layout.Vertical
	return p
}

func (p *processPicker) load() {
	a := p.a
	if p.loading {
		return
	}
	p.loading, p.loaded = true, true
	checked := map[string]bool{}
	for _, it := range p.items {
		if it.check.Value {
			checked[it.g.Key()] = true
		}
	}
	a.async(func() func() {
		gs, err := a.b.ProcessGroups()
		return func() {
			p.loading = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.err = ""
			p.items = nil
			for _, g := range gs {
				it := &procItem{g: g}
				it.check.Value = checked[g.Key()]
				p.items = append(p.items, it)
			}
		}
	})
}

func (p *processPicker) visible() []*procItem {
	q := fold(strings.TrimSpace(p.search.Text()))
	var out []*procItem
	for _, it := range p.items {
		g := it.g
		if it.check.Value || q == "" || fuzzy(fold(g.Name+" "+g.Path+" "+g.Company+" "+g.Product), q) {
			out = append(out, it)
		}
	}
	return out
}

func (p *processPicker) selected() []inventory.ProcGroup {
	var out []inventory.ProcGroup
	for _, it := range p.items {
		if it.check.Value {
			out = append(out, it.g)
		}
	}
	return out
}

func (p *processPicker) Layout(gtx C) D {
	a := p.a
	if !p.loaded {
		p.load()
	}
	for {
		if _, ok := p.search.Update(gtx); !ok {
			break
		}
	}
	if p.refresh.Clicked(gtx) {
		p.load()
	}
	if p.clear.Clicked(gtx) {
		for _, it := range p.items {
			it.check.Value = false
		}
	}
	sel := p.selected()
	if p.next.Clicked(gtx) && len(sel) > 0 && !p.working {
		p.working = true
		a.async(func() func() {
			prop, err := a.b.FromProcesses(sel)
			return func() {
				p.working = false
				if err != nil {
					a.toast(toastError, "No se pudo analizar la selección", err.Error())
					return
				}
				a.push(newReview(a, prop.Target, prop.Warnings, reviewBlock))
			}
		})
	}
	vis := p.visible()
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return a.input(gtx, &p.search, "Filtrar por exe, carpeta o empresa…", icSearch)
						}),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D {
							if p.loading {
								return a.spinner(gtx, 14, colAccent)
							}
							return a.label(fmt.Sprintf("%d ejecutables", len(p.items)), sizeSmall, colMuted)(gtx)
						}),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D { return a.button(gtx, &p.refresh, "", btnOpts{icon: icRefresh, disabled: p.loading}) }),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if p.err == "" {
					return D{}
				}
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colError, icAlert, "", p.err) })
			}),
			layout.Flexed(1, func(gtx C) D {
				return listFrame(gtx, func(gtx C) D {
					return material.List(a.th, &p.list).Layout(gtx, len(vis), func(gtx C, i int) D {
						return p.row(gtx, vis[i])
					})
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							if len(sel) == 0 {
								return a.label("Marca todos los procesos de la app (pueden tener nombres distintos).", sizeSmall, colMuted)(gtx)
							}
							names := make([]string, 0, len(sel))
							for _, g := range sel {
								names = append(names, g.Name)
							}
							return a.text(gtx, textStyle{size: sizeSmall, color: colText, lines: 1},
								fmt.Sprintf("%d seleccionados: %s", len(sel), strings.Join(names, ", ")))
						}),
						layout.Rigid(func(gtx C) D {
							if len(sel) == 0 {
								return D{}
							}
							return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
								return a.button(gtx, &p.clear, "Quitar selección", btnOpts{kind: btnGhost})
							})
						}),
						layout.Rigid(func(gtx C) D {
							if p.working {
								return a.spinner(gtx, 18, colAccent)
							}
							return a.button(gtx, &p.next, "Continuar", btnOpts{kind: btnPrimary, icon: icChevR, disabled: len(sel) == 0})
						}),
					)
				})
			}),
		)
	})
}

func (p *processPicker) row(gtx C, it *procItem) D {
	a := p.a
	g := it.g
	critical := safety.IsCritical(g.Name)
	if critical {
		it.check.Value = false
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Top: 7, Bottom: 7, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		title := g.Name
		if g.Count() > 1 {
			title = fmt.Sprintf("%s  ×%d", g.Name, g.Count())
		}
		sub := strings.Join(nonEmpty(g.Company, g.Path), "  ·  ")
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return a.checkRow(gtx, &it.check, title, sub, critical) }),
			layout.Rigid(func(gtx C) D {
				switch {
				case critical:
					return a.pill(gtx, "sistema", colMuted)
				case safety.IsGeneric(g.Name):
					return a.pill(gtx, "genérico", colWarning)
				}
				return D{}
			}),
		)
	})
}

// ---------------------------------------------------------------------------
// Por patrón, con vista previa en vivo

type ruleForm struct {
	a                                      *App
	name, exe, path, company, product, cmd widget.Editor
	list                                   widget.List
	preview                                []inventory.ProcGroup
	perr                                   string
	dirtyAt                                time.Time
	seq                                    int
	checking                               bool
	next                                   widget.Clickable
	working                                bool
}

func newRuleForm(a *App) *ruleForm {
	f := &ruleForm{a: a}
	for _, e := range f.editors() {
		e.SingleLine = true
	}
	f.list.Axis = layout.Vertical
	return f
}

func (f *ruleForm) editors() []*widget.Editor {
	return []*widget.Editor{&f.name, &f.exe, &f.path, &f.company, &f.product, &f.cmd}
}

func (f *ruleForm) rule() config.ProcessRule {
	return config.ProcessRule{
		Name:            strings.TrimSpace(f.exe.Text()),
		Path:            strings.TrimSpace(f.path.Text()),
		Company:         strings.TrimSpace(f.company.Text()),
		Product:         strings.TrimSpace(f.product.Text()),
		CmdlineContains: strings.TrimSpace(f.cmd.Text()),
	}
}

func (f *ruleForm) Layout(gtx C) D {
	a := f.a
	for i, e := range f.editors() {
		for {
			ev, ok := e.Update(gtx)
			if !ok {
				break
			}
			if _, ch := ev.(widget.ChangeEvent); ch && i > 0 {
				f.dirtyAt = time.Now()
			}
		}
	}
	r := f.rule()
	if !f.dirtyAt.IsZero() && time.Since(f.dirtyAt) > 350*time.Millisecond {
		f.dirtyAt = time.Time{}
		f.check(r)
	} else if !f.dirtyAt.IsZero() {
		gtx.Execute(opInvalidateAt(f.dirtyAt.Add(360 * time.Millisecond)))
	}
	if f.next.Clicked(gtx) && !f.working && !r.IsEmpty() && f.perr == "" {
		f.working = true
		name := strings.TrimSpace(f.name.Text())
		a.async(func() func() {
			prop, err := a.b.FromRule(r, name)
			return func() {
				f.working = false
				if err != nil {
					a.toast(toastError, "Regla no válida", err.Error())
					return
				}
				a.push(newReview(a, prop.Target, prop.Warnings, reviewBlock))
			}
		})
	}
	field := func(label, hint string, e *widget.Editor) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return layout.Inset{Bottom: 5}.Layout(gtx, a.label(label, sizeSmall, colMuted)) }),
				layout.Rigid(func(gtx C) D { return a.input(gtx, e, hint, "") }),
			)
		}
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return material.List(a.th, &f.list).Layout(gtx, 1, func(gtx C, _ int) D {
					return layout.Inset{Right: 20}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(a.para("Un proceso coincide si cumple TODOS los campos que rellenes. Admiten comodines * y ?.", sizeSmall, colMuted)),
							layout.Rigid(gap(14)),
							layout.Rigid(field("Nombre de la app (opcional)", "p. ej. Shady Toolbar", &f.name)),
							layout.Rigid(gap(12)),
							layout.Rigid(field("Nombre del ejecutable", "p. ej. fk_*.exe", &f.exe)),
							layout.Rigid(gap(12)),
							layout.Rigid(field("Ruta o carpeta", `p. ej. *\ShadyToolbar\*`, &f.path)),
							layout.Rigid(gap(12)),
							layout.Rigid(func(gtx C) D {
								return grid(gtx, 2, 12, 0, field("Empresa", "p. ej. Shady Software*", &f.company), field("Producto", "p. ej. Shady*", &f.product))
							}),
							layout.Rigid(gap(12)),
							layout.Rigid(field("La línea de comandos contiene", `p. ej. st.dll,Run`, &f.cmd)),
							layout.Rigid(gap(18)),
							layout.Rigid(func(gtx C) D {
								if f.working {
									return a.spinner(gtx, 18, colAccent)
								}
								return a.button(gtx, &f.next, "Continuar", btnOpts{kind: btnPrimary, icon: icChevR, disabled: r.IsEmpty() || f.perr != ""})
							}),
						)
					})
				})
			}),
			layout.Flexed(1, func(gtx C) D { return f.previewPane(gtx, r) }),
		)
	})
}

func (f *ruleForm) check(r config.ProcessRule) {
	a := f.a
	f.seq++
	seq := f.seq
	if r.IsEmpty() {
		f.preview, f.perr, f.checking = nil, "", false
		return
	}
	f.checking = true
	a.async(func() func() {
		gs, err := a.b.PreviewRule(r)
		return func() {
			if seq != f.seq {
				return // llegó tarde: ya se escribió otra cosa
			}
			f.checking = false
			f.preview = gs
			f.perr = ""
			if err != nil {
				f.perr = err.Error()
			}
		}
	})
}

func (f *ruleForm) previewPane(gtx C, r config.ProcessRule) D {
	a := f.a
	return listFrame(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, a.sectionTitle("Coincidencias en vivo")),
						layout.Rigid(func(gtx C) D {
							if f.checking {
								return a.spinner(gtx, 12, colAccent)
							}
							return D{}
						}),
					)
				}),
				layout.Flexed(1, func(gtx C) D {
					switch {
					case r.IsEmpty():
						return a.emptyState(gtx, icCode, "Escribe un patrón", "Verás aquí qué procesos en ejecución coinciden mientras escribes.")
					case f.perr != "":
						return a.callout(gtx, colError, icBan, "Regla rechazada por seguridad", f.perr)
					case len(f.preview) == 0 && !f.checking:
						return a.callout(gtx, colAccent, icInfo, "Ningún proceso coincide ahora", "La regla es válida: AppGuard la aplicará cuando aparezca un proceso que cumpla el patrón.")
					}
					var rows []layout.FlexChild
					for _, g := range f.preview {
						g := g
						rows = append(rows, layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(iconW(icCPU, 14, colWarning)),
									layout.Rigid(spacer(8, 0)),
									layout.Flexed(1, func(gtx C) D {
										return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
											layout.Rigid(a.label(fmt.Sprintf("%s  ×%d", g.Name, g.Count()), sizeBody, colText)),
											layout.Rigid(a.mono(g.Path, colPlaceholder, 1)),
										)
									}),
								)
							})
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				}),
			)
		})
	})
}
