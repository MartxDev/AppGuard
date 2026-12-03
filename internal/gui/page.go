package gui

import (
	"fmt"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// scrollPage dibuja una página desplazable con un ancho máximo cómodo.
func (a *App) scrollPage(gtx C, list *widget.List, items ...layout.Widget) D {
	list.Axis = layout.Vertical
	return material.List(a.th, list).Layout(gtx, len(items), func(gtx C, i int) D {
		in := layout.Inset{Left: 28, Right: 28, Top: 0, Bottom: 0}
		if i == 0 {
			in.Top = 24
		}
		if i == len(items)-1 {
			in.Bottom = 28
		}
		return in.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(1080))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return items[i](gtx)
		})
	})
}

// header es el encabezado de una página: título, subtítulo y acciones.
func (a *App) header(title, sub string, actions ...layout.FlexChild) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
			children := []layout.FlexChild{
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.SemiBold, lines: 1}, title)
						}),
						layout.Rigid(func(gtx C) D {
							if sub == "" {
								return D{}
							}
							return layout.Inset{Top: 4}.Layout(gtx, a.para(sub, sizeBody, colMuted))
						}),
					)
				}),
			}
			for i, ac := range actions {
				if i > 0 {
					children = append(children, layout.Rigid(spacer(8, 0)))
				} else {
					children = append(children, layout.Rigid(spacer(16, 0)))
				}
				children = append(children, ac)
			}
			return layout.Flex{Alignment: layout.Start}.Layout(gtx, children...)
		})
	}
}

func gap(h unit.Dp) layout.Widget { return spacer(0, h) }

// ago describe cuánto hace de t.
func ago(t time.Time) string {
	if t.IsZero() {
		return "nunca"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "hace un momento"
	case d < time.Hour:
		return fmt.Sprintf("hace %d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("hace %d h", int(d.Hours()))
	case d < 48*time.Hour:
		return "ayer " + t.Format("15:04")
	case d < 7*24*time.Hour:
		return fmt.Sprintf("hace %d días", int(d.Hours()/24))
	}
	if t.Year() == time.Now().Year() {
		return t.Format("02/01 15:04")
	}
	return t.Format("02/01/2006 15:04")
}

// grid reparte widgets en columnas de igual ancho.
func grid(gtx C, cols int, gapX, gapY unit.Dp, items ...layout.Widget) D {
	if cols < 1 {
		cols = 1
	}
	var rows []layout.FlexChild
	for i := 0; i < len(items); i += cols {
		row := items[i:min(i+cols, len(items))]
		if i > 0 {
			rows = append(rows, layout.Rigid(spacer(0, gapY)))
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			var cs []layout.FlexChild
			for j := 0; j < cols; j++ {
				if j > 0 {
					cs = append(cs, layout.Rigid(spacer(gapX, 0)))
				}
				if j < len(row) {
					w := row[j]
					cs = append(cs, layout.Flexed(1, w))
				} else {
					cs = append(cs, layout.Flexed(1, func(gtx C) D { return D{} }))
				}
			}
			return layout.Flex{}.Layout(gtx, cs...)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// columns elige cuántas columnas caben con un ancho mínimo por columna.
func columns(gtx C, minW unit.Dp, maxCols int) int {
	n := gtx.Constraints.Max.X / gtx.Dp(minW)
	if n < 1 {
		n = 1
	}
	if n > maxCols {
		n = maxCols
	}
	return n
}
