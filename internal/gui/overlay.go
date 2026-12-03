package gui

import (
	"image"
	"strings"
	"time"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// ---------------------------------------------------------------------------
// Avisos dentro de la app (esquina inferior derecha)

type toastKind int

const (
	toastInfo toastKind = iota
	toastSuccess
	toastWarn
	toastError
)

type toast struct {
	kind        toastKind
	title, body string
	born        time.Time
	close       widget.Clickable
}

func (t *toast) ttl() time.Duration {
	if t.kind == toastError {
		return 10 * time.Second
	}
	return 6 * time.Second
}

// toast muestra un aviso breve. Se puede llamar solo desde el hilo de la UI.
func (a *App) toast(kind toastKind, title, body string) {
	a.toasts = append(a.toasts, &toast{kind: kind, title: title, body: body, born: time.Now()})
	if len(a.toasts) > 4 {
		a.toasts = a.toasts[len(a.toasts)-4:]
	}
	a.w.Invalidate()
}

func (a *App) layoutToasts(gtx C) {
	now := time.Now()
	var keep []*toast
	for _, t := range a.toasts {
		if t.close.Clicked(gtx) || now.Sub(t.born) > t.ttl() {
			continue
		}
		keep = append(keep, t)
	}
	a.toasts = keep
	if len(keep) == 0 {
		return
	}
	next := keep[0].born.Add(keep[0].ttl())
	for _, t := range keep {
		if e := t.born.Add(t.ttl()); e.Before(next) {
			next = e
		}
	}
	gtx.Execute(op.InvalidateCmd{At: next})

	w := gtx.Dp(360)
	margin := gtx.Dp(16)
	y := gtx.Constraints.Max.Y - gtx.Dp(26) - margin
	for i := len(keep) - 1; i >= 0; i-- {
		t := keep[i]
		m := op.Record(gtx.Ops)
		cg := gtx
		cg.Constraints = layout.Exact(image.Pt(w, 0))
		cg.Constraints.Max.Y = gtx.Dp(200)
		d := a.toastCard(cg, t)
		call := m.Stop()
		y -= d.Size.Y
		off := op.Offset(image.Pt(gtx.Constraints.Max.X-w-margin, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		y -= gtx.Dp(8)
	}
}

func (a *App) toastCard(gtx C, t *toast) D {
	col, ic := colAccent, icInfo
	switch t.kind {
	case toastSuccess:
		col, ic = colSuccess, icCheck
	case toastWarn:
		col, ic = colWarning, icShield
	case toastError:
		col, ic = colError, icAlert
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			sz := gtx.Constraints.Min
			// Sombra difusa sencilla.
			for i := 3; i >= 1; i-- {
				o := gtx.Dp(unit.Dp(i * 2))
				fillRect(gtx, alpha(colShadow, uint8(0x18*i)), image.Rect(-o/2, o/2, sz.X+o/2, sz.Y+o), gtx.Dp(10))
			}
			fillRect(gtx, colElevated, image.Rectangle{Max: sz}, gtx.Dp(8))
			strokeRect(gtx, colBorder, image.Rectangle{Max: sz}, gtx.Dp(8), max(1, gtx.Dp(1)))
			fillRect(gtx, col, image.Rect(0, gtx.Dp(10), gtx.Dp(3), sz.Y-gtx.Dp(10)), gtx.Dp(2))
			return D{Size: sz}
		}),
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Start}.Layout(gtx,
					layout.Rigid(iconW(ic, 16, col)),
					layout.Rigid(spacer(10, 0)),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.SemiBold, lines: 2}, t.title)
							}),
							layout.Rigid(func(gtx C) D {
								if t.body == "" {
									return D{}
								}
								return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D {
									return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 4}, t.body)
								})
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &t.close, "", btnOpts{kind: btnGhost, icon: icX, small: true})
					}),
				)
			})
		}),
	)
}

// ---------------------------------------------------------------------------
// Diálogo de confirmación

type dialog struct {
	a                *App
	title, body      string
	confirm          string
	danger           bool
	onYes            func(extra bool)
	extraLabel       string
	extra            widget.Bool
	yes, no, scrimCl widget.Clickable
}

// confirm abre un diálogo modal. Si extraLabel no está vacío se muestra una
// casilla cuyo valor recibe onYes.
func (a *App) confirm(title, body, confirm string, danger bool, extraLabel string, onYes func(extra bool)) {
	a.dialog = &dialog{a: a, title: title, body: body, confirm: confirm, danger: danger, onYes: onYes, extraLabel: extraLabel}
}

func (d *dialog) Layout(gtx C) {
	a := d.a
	if d.no.Clicked(gtx) || d.scrimCl.Clicked(gtx) {
		a.dialog = nil
		return
	}
	if d.yes.Clicked(gtx) {
		a.dialog = nil
		if d.onYes != nil {
			d.onYes(d.extra.Value)
		}
		return
	}
	scrim(gtx, &d.scrimCl)
	layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Dp(440)
		gtx.Constraints.Max.X = gtx.Dp(440)
		return elevated(gtx, func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				kind := btnPrimary
				ic, col := icInfo, colAccent
				if d.danger {
					kind, ic, col = btnDanger, icAlert, colError
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(iconW(ic, 18, col)),
							layout.Rigid(spacer(10, 0)),
							layout.Flexed(1, a.bold(d.title, sizeLarge, colText)),
						)
					}),
					layout.Rigid(spacer(0, 10)),
					layout.Rigid(a.para(d.body, sizeBody, colMuted)),
					layout.Rigid(func(gtx C) D {
						if d.extraLabel == "" {
							return D{}
						}
						return layout.Inset{Top: 14}.Layout(gtx, func(gtx C) D {
							return a.checkRow(gtx, &d.extra, d.extraLabel, "", false)
						})
					}),
					layout.Rigid(spacer(0, 20)),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return a.button(gtx, &d.no, "Cancelar", btnOpts{}) }),
							layout.Rigid(spacer(8, 0)),
							layout.Rigid(func(gtx C) D { return a.button(gtx, &d.yes, d.confirm, btnOpts{kind: kind}) }),
						)
					}),
				)
			})
		})
	})
}

// scrim oscurece el fondo y captura los clics fuera del diálogo.
func scrim(gtx C, c *widget.Clickable) {
	paint.FillShape(gtx.Ops, colScrim, clip.Rect{Max: gtx.Constraints.Max}.Op())
	c.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Max} })
}

// elevated dibuja una superficie flotante con sombra.
func elevated(gtx C, w layout.Widget) D {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			sz := gtx.Constraints.Min
			for i := 4; i >= 1; i-- {
				o := gtx.Dp(unit.Dp(i * 3))
				fillRect(gtx, alpha(colShadow, uint8(0x14*i)), image.Rect(-o/2, o/3, sz.X+o/2, sz.Y+o), gtx.Dp(12))
			}
			fillRect(gtx, colElevated, image.Rectangle{Max: sz}, gtx.Dp(10))
			strokeRect(gtx, colBorder, image.Rectangle{Max: sz}, gtx.Dp(10), max(1, gtx.Dp(1)))
			// Bloquea los clics para que no lleguen al fondo.
			area := clip.Rect{Max: sz}.Push(gtx.Ops)
			event.Op(gtx.Ops, &sz)
			pointer.CursorDefault.Add(gtx.Ops)
			area.Pop()
			return D{Size: sz}
		}),
		layout.Stacked(w),
	)
}

// ---------------------------------------------------------------------------
// Paleta de comandos (Ctrl+K), como la de Zed

type command struct {
	title, hint string
	icon        iconName
	run         func()
	click       widget.Clickable
}

type palette struct {
	a        *App
	open     bool
	ed       widget.Editor
	list     widget.List
	sel      int
	cmds     []*command
	filtered []*command
	scrimCl  widget.Clickable
	focusReq bool
}

func newPalette(a *App) *palette {
	p := &palette{a: a}
	p.ed.SingleLine = true
	p.ed.Submit = true
	p.list.Axis = layout.Vertical
	return p
}

func (p *palette) toggle(gtx C) {
	if p.open {
		p.close()
		return
	}
	p.open = true
	p.sel = 0
	p.ed.SetText("")
	p.cmds = p.a.commands()
	p.filter()
	p.focusReq = true
}

func (p *palette) close() {
	p.open = false
	p.a.w.Invalidate()
}

func (p *palette) filter() {
	q := fold(strings.TrimSpace(p.ed.Text()))
	p.filtered = p.filtered[:0]
	for _, c := range p.cmds {
		if q == "" || fuzzy(fold(c.title+" "+c.hint), q) {
			p.filtered = append(p.filtered, c)
		}
	}
	if p.sel >= len(p.filtered) {
		p.sel = max(0, len(p.filtered)-1)
	}
}

func (p *palette) run(c *command) {
	p.close()
	if c.run != nil {
		c.run()
	}
}

func (p *palette) Layout(gtx C) {
	a := p.a
	if p.scrimCl.Clicked(gtx) {
		p.close()
		return
	}
	if p.focusReq {
		gtx.Execute(key.FocusCmd{Tag: &p.ed})
		p.focusReq = false
	}
	for {
		ev, ok := p.ed.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			p.sel = 0
			p.filter()
		case widget.SubmitEvent:
			if p.sel < len(p.filtered) {
				p.run(p.filtered[p.sel])
				return
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &p.ed, Name: key.NameUpArrow},
			key.Filter{Focus: &p.ed, Name: key.NameDownArrow},
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			if e.Name == key.NameUpArrow && p.sel > 0 {
				p.sel--
			} else if e.Name == key.NameDownArrow && p.sel < len(p.filtered)-1 {
				p.sel++
			}
			p.list.ScrollTo(p.sel)
		}
	}
	for _, c := range p.filtered {
		if c.click.Clicked(gtx) {
			p.run(c)
			return
		}
	}
	scrim(gtx, &p.scrimCl)
	layout.Inset{Top: unit.Dp(90)}.Layout(gtx, func(gtx C) D {
		return layout.N.Layout(gtx, func(gtx C) D {
			w := gtx.Dp(560)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			return elevated(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(iconW(icSearch, 16, colPlaceholder)),
								layout.Rigid(spacer(10, 0)),
								layout.Flexed(1, func(gtx C) D {
									e := material.Editor(a.th, &p.ed, "Escribe una acción: bloquear, desinstalar, servicio, avisos…")
									e.Color, e.HintColor, e.TextSize = colText, colPlaceholder, sizeLarge
									e.SelectionColor = alpha(colAccent, 0x50)
									return e.Layout(gtx)
								}),
							)
						})
					}),
					layout.Rigid(func(gtx C) D { return hline(gtx, colBorder) }),
					layout.Rigid(func(gtx C) D {
						if len(p.filtered) == 0 {
							return layout.UniformInset(16).Layout(gtx, a.label("No hay acciones que coincidan.", sizeBody, colMuted))
						}
						gtx.Constraints.Max.Y = gtx.Dp(380)
						return layout.UniformInset(6).Layout(gtx, func(gtx C) D {
							return material.List(a.th, &p.list).Layout(gtx, len(p.filtered), func(gtx C, i int) D {
								c := p.filtered[i]
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return rowClick(gtx, &c.click, i == p.sel, func(gtx C) D {
									return layout.Inset{Top: 7, Bottom: 7, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
										col := colMuted
										if i == p.sel {
											col = colAccent
										}
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(iconW(c.icon, 15, col)),
											layout.Rigid(spacer(10, 0)),
											layout.Flexed(1, a.label(c.title, sizeBody, colText)),
											layout.Rigid(a.label(c.hint, sizeSmall, colPlaceholder)),
										)
									})
								})
							})
						})
					}),
					layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 6, Bottom: 6, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return a.kbd(gtx, "↑↓") }),
								layout.Rigid(spacer(6, 0)),
								layout.Rigid(a.label("moverse", sizeXS, colPlaceholder)),
								layout.Rigid(spacer(14, 0)),
								layout.Rigid(func(gtx C) D { return a.kbd(gtx, "Enter") }),
								layout.Rigid(spacer(6, 0)),
								layout.Rigid(a.label("ejecutar", sizeXS, colPlaceholder)),
								layout.Rigid(spacer(14, 0)),
								layout.Rigid(func(gtx C) D { return a.kbd(gtx, "Esc") }),
								layout.Rigid(spacer(6, 0)),
								layout.Rigid(a.label("cerrar", sizeXS, colPlaceholder)),
							)
						})
					}),
				)
			})
		})
	})
}

// fold pasa a minúsculas y quita tildes para buscar sin importar acentos.
func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'á', 'à', 'ä':
			r = 'a'
		case 'é', 'è', 'ë':
			r = 'e'
		case 'í', 'ì', 'ï':
			r = 'i'
		case 'ó', 'ò', 'ö':
			r = 'o'
		case 'ú', 'ù', 'ü':
			r = 'u'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fuzzy indica si todas las palabras de q aparecen en s (en cualquier orden).
func fuzzy(s, q string) bool {
	for _, w := range strings.FieldsFunc(q, unicode.IsSpace) {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

func upper(s string) string { return strings.ToUpper(s) }
