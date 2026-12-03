package gui

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// ---------------------------------------------------------------------------
// Primitivas de dibujo

func fillRect(gtx C, col color.NRGBA, r image.Rectangle, radius int) {
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(r, radius).Op(gtx.Ops))
}

func strokeRect(gtx C, col color.NRGBA, r image.Rectangle, radius, width int) {
	rr := clip.UniformRRect(r, radius)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(width)}.Op())
}

// frame dibuja fondo y borde del tamaño mínimo de las restricciones.
func frame(gtx C, bg, border color.NRGBA, radius unit.Dp) D {
	sz := gtx.Constraints.Min
	r := image.Rectangle{Max: sz}
	rad := gtx.Dp(radius)
	if bg.A > 0 {
		fillRect(gtx, bg, r, rad)
	}
	if border.A > 0 {
		strokeRect(gtx, border, r, rad, max(1, gtx.Dp(1)))
	}
	return D{Size: sz}
}

// panel envuelve w con fondo, borde y relleno.
func panel(gtx C, bg, border color.NRGBA, radius, pad unit.Dp, w layout.Widget) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, bg, border, radius) },
		func(gtx C) D { return layout.UniformInset(pad).Layout(gtx, w) })
}

func card(gtx C, w layout.Widget) D {
	return panel(gtx, colSurface, colBorderSoft, 8, 16, w)
}

// hline es un separador horizontal de 1 px que ocupa todo el ancho.
func hline(gtx C, col color.NRGBA) D {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: sz}.Op())
	return D{Size: sz}
}

func vline(gtx C, col color.NRGBA) D {
	w := max(1, gtx.Dp(1))
	sz := image.Pt(w, gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: sz}.Op())
	return D{Size: sz}
}

func spacer(w, h unit.Dp) layout.Widget {
	return func(gtx C) D { return D{Size: image.Pt(gtx.Dp(w), gtx.Dp(h))} }
}

func dot(gtx C, col color.NRGBA, size unit.Dp) D {
	px := gtx.Dp(size)
	paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(px, px)}.Op(gtx.Ops))
	return D{Size: image.Pt(px, px)}
}

// ---------------------------------------------------------------------------
// Texto

type textStyle struct {
	size   unit.Sp
	color  color.NRGBA
	weight font.Weight
	mono   bool
	lines  int
	align  text.Alignment
}

func (a *App) text(gtx C, st textStyle, s string) D {
	l := material.Label(a.th, st.size, s)
	l.Color = st.color
	l.Font.Weight = st.weight
	if st.mono {
		l.Font.Typeface = faceMono
	}
	l.MaxLines = st.lines
	l.Alignment = st.align
	if st.lines > 0 {
		l.Truncator = "…"
	}
	return l.Layout(gtx)
}

func (a *App) label(s string, size unit.Sp, col color.NRGBA) layout.Widget {
	return func(gtx C) D { return a.text(gtx, textStyle{size: size, color: col, lines: 1}, s) }
}

func (a *App) bold(s string, size unit.Sp, col color.NRGBA) layout.Widget {
	return func(gtx C) D {
		return a.text(gtx, textStyle{size: size, color: col, weight: font.SemiBold, lines: 1}, s)
	}
}

func (a *App) para(s string, size unit.Sp, col color.NRGBA) layout.Widget {
	return func(gtx C) D { return a.text(gtx, textStyle{size: size, color: col}, s) }
}

func (a *App) mono(s string, col color.NRGBA, lines int) layout.Widget {
	return func(gtx C) D { return a.text(gtx, textStyle{size: sizeSmall, color: col, mono: true, lines: lines}, s) }
}

// sectionTitle es el rótulo de sección en mayúsculas pequeñas, como en Zed.
func (a *App) sectionTitle(s string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
			return a.text(gtx, textStyle{size: sizeXS, color: colPlaceholder, weight: font.SemiBold, lines: 1}, upper(s))
		})
	}
}

// ---------------------------------------------------------------------------
// Botones

type btnKind int

const (
	btnSecondary btnKind = iota
	btnPrimary
	btnGhost
	btnDanger
)

type btnOpts struct {
	kind     btnKind
	icon     iconName
	disabled bool
	small    bool
	full     bool
}

// button dibuja un botón compacto al estilo Zed.
func (a *App) button(gtx C, c *widget.Clickable, label string, o btnOpts) D {
	if !o.full {
		gtx.Constraints.Min = image.Point{} // tamaño natural salvo que se pida ancho completo
	}
	if o.disabled {
		gtx = gtx.Disabled()
	}
	fg, bg, border := colText, colElement, colBorder
	hover := c.Hovered() && !o.disabled
	switch o.kind {
	case btnPrimary:
		fg, bg, border = rgb(0x10141a), colAccent, colAccent
		if hover {
			bg, border = rgb(0x8bbcef), rgb(0x8bbcef)
		}
	case btnDanger:
		fg, bg, border = colError, alpha(colError, 0x18), alpha(colError, 0x70)
		if hover {
			bg = alpha(colError, 0x30)
		}
	case btnGhost:
		fg, bg, border = colMuted, color.NRGBA{}, color.NRGBA{}
		if hover {
			bg, fg = colHover, colText
		}
	default:
		if hover {
			bg = colHover
		}
	}
	if c.Pressed() && !o.disabled {
		bg = colSelected
		if o.kind == btnPrimary {
			bg = colAccentStrong
		}
	}
	if o.disabled {
		fg = alpha(fg, 0x70)
		bg = alpha(bg, bg.A/2)
		border = alpha(border, border.A/2)
	}
	padV, padH := unit.Dp(6), unit.Dp(12)
	size := sizeBody
	if o.small {
		padV, padH, size = 3, 8, sizeSmall
	}
	if label == "" {
		padH = padV + 1
	}
	return c.Layout(gtx, func(gtx C) D {
		if o.full {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, border, 5)
				if !o.disabled {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				return d
			},
			func(gtx C) D {
				return layout.Inset{Top: padV, Bottom: padV, Left: padH, Right: padH}.Layout(gtx, func(gtx C) D {
					items := []layout.FlexChild{}
					if o.icon != "" {
						isz := unit.Dp(15)
						if o.small {
							isz = 13
						}
						items = append(items, layout.Rigid(iconW(o.icon, isz, fg)))
						if label != "" {
							items = append(items, layout.Rigid(spacer(6, 0)))
						}
					}
					if label != "" {
						items = append(items, layout.Rigid(func(gtx C) D {
							return a.text(gtx, textStyle{size: size, color: fg, weight: font.Medium, lines: 1}, label)
						}))
					}
					fl := layout.Flex{Alignment: layout.Middle}
					if o.full {
						fl.Spacing = layout.SpaceSides
					}
					return fl.Layout(gtx, items...)
				})
			})
	})
}

// ---------------------------------------------------------------------------
// Interruptor, casilla y radio

// toggle es un interruptor deslizante.
func (a *App) toggle(gtx C, b *widget.Bool, disabled bool) D {
	if disabled {
		gtx = gtx.Disabled()
	}
	return b.Layout(gtx, func(gtx C) D {
		w, h := gtx.Dp(30), gtx.Dp(17)
		track := colSelected
		if b.Value {
			track = colAccent
		}
		if disabled {
			track = alpha(track, 0x60)
		}
		fillRect(gtx, track, image.Rect(0, 0, w, h), h/2)
		k := h - gtx.Dp(4)
		x := gtx.Dp(2)
		if b.Value {
			x = w - k - gtx.Dp(2)
		}
		knob := rgb(0xf2f4f7)
		if !b.Value {
			knob = colMuted
		}
		paint.FillShape(gtx.Ops, knob, clip.Ellipse{Min: image.Pt(x, gtx.Dp(2)), Max: image.Pt(x+k, gtx.Dp(2)+k)}.Op(gtx.Ops))
		if !disabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return D{Size: image.Pt(w, h)}
	})
}

func (a *App) checkboxBox(gtx C, on, hover bool) D {
	sz := gtx.Dp(15)
	r := image.Rect(0, 0, sz, sz)
	if on {
		fillRect(gtx, colAccent, r, gtx.Dp(3))
		off := op.Offset(image.Pt(gtx.Dp(1.5), gtx.Dp(1.5))).Push(gtx.Ops)
		drawIcon(gtx, icCheck, 12, rgb(0x10141a))
		off.Pop()
	} else {
		bg := colElement
		if hover {
			bg = colHover
		}
		fillRect(gtx, bg, r, gtx.Dp(3))
		strokeRect(gtx, colBorder, r, gtx.Dp(3), max(1, gtx.Dp(1)))
	}
	return D{Size: image.Pt(sz, sz)}
}

// checkRow es una casilla con su texto (y opcionalmente un subtítulo).
func (a *App) checkRow(gtx C, b *widget.Bool, label, sub string, disabled bool) D {
	if disabled {
		gtx = gtx.Disabled()
	}
	return b.Layout(gtx, func(gtx C) D {
		fg := colText
		if disabled {
			fg = colPlaceholder
		}
		return layout.Flex{Alignment: layout.Start}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D { return a.checkboxBox(gtx, b.Value, b.Hovered()) })
			}),
			layout.Rigid(spacer(10, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.text(gtx, textStyle{size: sizeBody, color: fg, lines: 2}, label) }),
					layout.Rigid(func(gtx C) D {
						if sub == "" {
							return D{}
						}
						return a.text(gtx, textStyle{size: sizeSmall, color: colPlaceholder, lines: 2}, sub)
					}),
				)
			}),
		)
	})
}

// radioCard es una opción grande seleccionable (para elegir la acción).
func (a *App) radioCard(gtx C, c *widget.Clickable, selected bool, ic iconName, title, desc string) D {
	return c.Layout(gtx, func(gtx C) D {
		border := colBorderSoft
		bg := colSurface
		if selected {
			border, bg = colAccent, alpha(colAccent, 0x14)
		} else if c.Hovered() {
			bg = colHover
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, border, 8)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							col := colMuted
							if selected {
								col = colAccent
							}
							return drawIcon(gtx, ic, 20, col)
						}),
						layout.Rigid(spacer(12, 0)),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.bold(title, sizeBody, colText)),
								layout.Rigid(spacer(0, 3)),
								layout.Rigid(func(gtx C) D { return a.text(gtx, textStyle{size: sizeSmall, color: colMuted}, desc) }),
							)
						}),
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(16)
							r := image.Rect(0, 0, sz, sz)
							paint.FillShape(gtx.Ops, colBorder, clip.Stroke{Path: clip.Ellipse(r).Path(gtx.Ops), Width: float32(max(1, gtx.Dp(1.5)))}.Op())
							if selected {
								in := gtx.Dp(4)
								paint.FillShape(gtx.Ops, colAccent, clip.Ellipse{Min: image.Pt(in, in), Max: image.Pt(sz-in, sz-in)}.Op(gtx.Ops))
							}
							return D{Size: image.Pt(sz, sz)}
						}),
					)
				})
			})
	})
}

// ---------------------------------------------------------------------------
// Campo de texto

func (a *App) input(gtx C, ed *widget.Editor, hint string, ic iconName) D {
	focused := gtx.Focused(ed)
	border := colBorder
	if focused {
		border = colAccent
	}
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colElement, border, 5) },
		func(gtx C) D {
			return layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if ic == "" {
							return D{}
						}
						return layout.Inset{Right: 8}.Layout(gtx, iconW(ic, 15, colPlaceholder))
					}),
					layout.Flexed(1, func(gtx C) D {
						e := material.Editor(a.th, ed, hint)
						e.Color = colText
						e.HintColor = colPlaceholder
						e.SelectionColor = alpha(colAccent, 0x50)
						e.TextSize = sizeBody
						return e.Layout(gtx)
					}),
				)
			})
		})
}

// ---------------------------------------------------------------------------
// Insignias, avisos y estados

// pill es una etiqueta pequeña con color.
func (a *App) pill(gtx C, s string, col color.NRGBA) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, alpha(col, 0x22), alpha(col, 0x55), 9) },
		func(gtx C) D {
			return layout.Inset{Top: 1, Bottom: 1, Left: 7, Right: 7}.Layout(gtx, func(gtx C) D {
				return a.text(gtx, textStyle{size: sizeXS, color: col, weight: font.Medium, lines: 1}, s)
			})
		})
}

// callout es un aviso con icono (información, aviso o error).
func (a *App) callout(gtx C, col color.NRGBA, ic iconName, title, body string) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, alpha(col, 0x14), alpha(col, 0x50), 6) },
		func(gtx C) D {
			return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Start}.Layout(gtx,
					layout.Rigid(iconW(ic, 16, col)),
					layout.Rigid(spacer(10, 0)),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								if title == "" {
									return D{}
								}
								return layout.Inset{Bottom: 2}.Layout(gtx, a.bold(title, sizeBody, colText))
							}),
							layout.Rigid(func(gtx C) D {
								if body == "" {
									return D{}
								}
								return a.text(gtx, textStyle{size: sizeSmall, color: colMuted}, body)
							}),
						)
					}),
				)
			})
		})
}

// spinner es un arco giratorio (pide redibujar mientras se ve).
func (a *App) spinner(gtx C, size unit.Dp, col color.NRGBA) D {
	px := gtx.Dp(size)
	t := float64(time.Now().UnixMilli()%1000) / 1000
	start := float32(t * 2 * math.Pi)
	c := f32.Pt(float32(px)/2, float32(px)/2)
	r := float32(px)/2 - float32(gtx.Dp(1.5))
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(c.X+r*float32(math.Cos(float64(start))), c.Y+r*float32(math.Sin(float64(start)))))
	p.ArcTo(c, c, 1.5*math.Pi)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
	gtx.Execute(op.InvalidateCmd{})
	return D{Size: image.Pt(px, px)}
}

// progressBar indeterminada (barra que se desliza) o determinada (0..1).
func (a *App) progressBar(gtx C, frac float32, indeterminate bool) D {
	w, h := gtx.Constraints.Max.X, gtx.Dp(3)
	fillRect(gtx, colSelected, image.Rect(0, 0, w, h), h/2)
	if indeterminate {
		t := float32(time.Now().UnixMilli()%1400) / 1400
		seg := w / 3
		x := int(float32(w+seg)*t) - seg
		r := image.Rect(max(0, x), 0, min(w, x+seg), h)
		if r.Dx() > 0 {
			fillRect(gtx, colAccent, r, h/2)
		}
		gtx.Execute(op.InvalidateCmd{})
	} else {
		fillRect(gtx, colAccent, image.Rect(0, 0, int(float32(w)*clamp01(frac)), h), h/2)
	}
	return D{Size: image.Pt(w, h)}
}

func clamp01(f float32) float32 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// emptyState es el mensaje centrado de "no hay nada".
func (a *App) emptyState(gtx C, ic iconName, title, body string) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return panel(gtx, colSurface, colBorderSoft, 12, 14, iconW(ic, 26, colMuted))
			}),
			layout.Rigid(spacer(0, 14)),
			layout.Rigid(a.bold(title, sizeLarge, colText)),
			layout.Rigid(spacer(0, 4)),
			layout.Rigid(func(gtx C) D {
				return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, align: text.Middle}, body)
			}),
		)
	})
}

// kbd dibuja una tecla (p. ej. "Ctrl" "K").
func (a *App) kbd(gtx C, s string) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colElement, colBorder, 4) },
		func(gtx C) D {
			return layout.Inset{Top: 0, Bottom: 1, Left: 5, Right: 5}.Layout(gtx, func(gtx C) D {
				return a.text(gtx, textStyle{size: sizeXS, color: colMuted, lines: 1}, s)
			})
		})
}

// rowClick dibuja una fila clicable con fondo al pasar el ratón o al estar
// seleccionada.
func rowClick(gtx C, c *widget.Clickable, selected bool, w layout.Widget) D {
	return c.Layout(gtx, func(gtx C) D {
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				sz := gtx.Constraints.Min
				switch {
				case selected:
					fillRect(gtx, colSelected, image.Rectangle{Max: sz}, gtx.Dp(4))
				case c.Hovered():
					fillRect(gtx, colHover, image.Rectangle{Max: sz}, gtx.Dp(4))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return D{Size: sz}
			}, w)
	})
}
