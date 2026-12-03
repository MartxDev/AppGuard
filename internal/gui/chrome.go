package gui

import (
	"image"

	"gioui.org/app"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/brand"
)

// La ventana no tiene decoración nativa: la barra superior de AppGuard hace
// de barra de título. Windows sigue gestionando el arrastre (HTCAPTION), el
// doble clic para maximizar, el ajuste a los bordes y el redimensionado.

const (
	titleBarH  unit.Dp = 40
	winButtonW unit.Dp = 46
)

// Iconos de los botones de la ventana (más finos que los de la interfaz).
const (
	icWinMin     iconName = "M6 12 H18"
	icWinMax     iconName = "M6.5 6.5 H17.5 V17.5 H6.5 Z"
	icWinRestore iconName = "M9 6 H18 V15 M6 9 H15 V18 H6 Z"
	icWinClose   iconName = "M6.5 6.5 L17.5 17.5 M17.5 6.5 L6.5 17.5"
)

var colCloseHover = rgb(0xc42b1c) // el rojo del botón cerrar de Windows

// perform pide una acción a la ventana (si la hay).
func (a *App) perform(act system.Action) {
	if a.w != nil {
		a.w.Perform(act)
	}
}

func (a *App) handleWindowControls(gtx C) {
	if a.minBtn.Clicked(gtx) {
		a.perform(system.ActionMinimize)
	}
	if a.maxBtn.Clicked(gtx) {
		a.toggleMaximize()
	}
	if a.closeBtn.Clicked(gtx) {
		a.perform(system.ActionClose)
	}
}

func (a *App) toggleMaximize() {
	if a.winMode == app.Maximized {
		a.perform(system.ActionUnmaximize)
	} else {
		a.perform(system.ActionMaximize)
	}
}

// moveArea marca r como zona para arrastrar la ventana. Debe dibujarse
// antes (por debajo) de los controles clicables que haya encima.
func moveArea(gtx C, r image.Rectangle) {
	area := clip.Rect(r).Push(gtx.Ops)
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	area.Pop()
}

// windowControls dibuja minimizar, maximizar/restaurar y cerrar.
func (a *App) windowControls(gtx C) D {
	maxIc := icWinMax
	if a.winMode == app.Maximized {
		maxIc = icWinRestore
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.winButton(gtx, &a.minBtn, icWinMin, false) }),
		layout.Rigid(func(gtx C) D { return a.winButton(gtx, &a.maxBtn, maxIc, false) }),
		layout.Rigid(func(gtx C) D { return a.winButton(gtx, &a.closeBtn, icWinClose, true) }),
	)
}

func (a *App) winButton(gtx C, c *widget.Clickable, ic iconName, danger bool) D {
	sz := image.Pt(gtx.Dp(winButtonW), gtx.Dp(titleBarH))
	gtx.Constraints = layout.Exact(sz)
	return c.Layout(gtx, func(gtx C) D {
		fg := colMuted
		switch {
		case danger && c.Pressed():
			paint.FillShape(gtx.Ops, alpha(colCloseHover, 0xc0), clip.Rect{Max: sz}.Op())
			fg = colAccentStrong
		case danger && c.Hovered():
			paint.FillShape(gtx.Ops, colCloseHover, clip.Rect{Max: sz}.Op())
			fg = colAccentStrong
		case c.Pressed():
			paint.FillShape(gtx.Ops, colSelected, clip.Rect{Max: sz}.Op())
			fg = colText
		case c.Hovered():
			paint.FillShape(gtx.Ops, colHover, clip.Rect{Max: sz}.Op())
			fg = colText
		}
		pointer.CursorDefault.Add(gtx.Ops)
		isz := gtx.Dp(16)
		off := op.Offset(image.Pt((sz.X-isz)/2, (sz.Y-isz)/2)).Push(gtx.Ops)
		drawIcon(gtx, ic, 16, fg)
		off.Pop()
		return D{Size: sz}
	})
}

// titleBar es la barra superior: logo, migas de pan, buscador y los
// controles de la ventana. El hueco libre sirve para arrastrarla.
func (a *App) titleBar(gtx C) D {
	h := gtx.Dp(titleBarH)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	paint.FillShape(gtx.Ops, colChrome, clip.Rect{Max: image.Pt(w, h)}.Op())
	moveArea(gtx, image.Rect(0, 0, w, h))
	s := a.section()
	if len(a.crumbs) < len(s.stack) {
		a.crumbs = make([]widget.Clickable, len(s.stack)+4)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			// Center pone a cero los mínimos: centra en vertical sin estirar.
			return layout.Center.Layout(gtx, func(gtx C) D {
				return layout.Inset{Left: 12, Right: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(logoW(20)),
						layout.Rigid(spacer(8, 0)),
						layout.Rigid(a.bold(brand.Name, sizeBody, colText)),
						layout.Rigid(spacer(14, 0)),
						layout.Rigid(func(gtx C) D {
							if len(s.stack) <= 1 {
								return D{}
							}
							return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
								return a.button(gtx, &a.backBtn, "", btnOpts{kind: btnGhost, icon: icArrowL, small: true})
							})
						}),
						layout.Flexed(1, func(gtx C) D { return a.breadcrumbs(gtx, s) }),
						layout.Rigid(func(gtx C) D {
							if !a.b.IsDemo() {
								return D{}
							}
							return layout.Inset{Right: 10}.Layout(gtx, func(gtx C) D {
								return a.pill(gtx, "DEMO · no cambia nada", colWarning)
							})
						}),
						layout.Rigid(a.paletteButton),
					)
				})
			})
		}),
		layout.Rigid(a.windowControls),
	)
}

// windowChrome pone la zona de arrastre y los controles de la ventana sobre
// una pantalla sin barra (el asistente de instalación).
func (a *App) windowChrome(gtx C) {
	h := gtx.Dp(titleBarH)
	w := gtx.Constraints.Max.X
	moveArea(gtx, image.Rect(0, 0, w, h))
	cw := 3 * gtx.Dp(winButtonW)
	off := op.Offset(image.Pt(w-cw, 0)).Push(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints = layout.Exact(image.Pt(cw, h))
	a.windowControls(cgtx)
	off.Pop()
}
