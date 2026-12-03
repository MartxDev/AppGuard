package gui

import (
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"strings"
	"time"
	"unicode"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"appguard/internal/events"
)

// ---------------------------------------------------------------------------
// Datos por día

// perDay reparte los eventos de tipo kind en los últimos days días (el
// último elemento es hoy), sumando su Count.
func perDay(evs []events.Event, kind events.Kind, days int, now time.Time) []int {
	out := make([]int, days)
	today := startOfDay(now)
	for _, e := range evs {
		if e.Kind != kind {
			continue
		}
		d := int(today.Sub(startOfDay(e.Time)).Hours()/24 + 0.5)
		if d < 0 || d >= days {
			continue
		}
		out[days-1-d] += max(1, e.Count)
	}
	return out
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

// niceMax redondea hacia arriba a un tope cómodo para el eje (par, ≥ 4).
func niceMax(v int) int {
	if v <= 4 {
		return 4
	}
	for _, s := range []int{6, 8, 10, 12, 16, 20, 30, 40, 50, 60, 80, 100} {
		if v <= s {
			return s
		}
	}
	return (v + 99) / 100 * 100
}

// ---------------------------------------------------------------------------
// Gráficas

// miniBars dibuja barras pequeñas (las de las tarjetas de resumen).
func miniBars(gtx C, vals []int, col color.NRGBA) D {
	bw, gap, h := gtx.Dp(4), gtx.Dp(2), gtx.Dp(30)
	mx := 0
	for _, v := range vals {
		mx = max(mx, v)
	}
	w := len(vals)*(bw+gap) - gap
	for i, v := range vals {
		bh := gtx.Dp(3)
		c := alpha(col, 0x5a)
		if v > 0 && mx > 0 {
			bh = max(bh, h*v/mx)
			c = col
		}
		x := i * (bw + gap)
		fillRect(gtx, c, image.Rect(x, h-bh, x+bw, h), gtx.Dp(2))
	}
	return D{Size: image.Pt(max(w, 0), h)}
}

// sparkLine dibuja una línea con el área rellena debajo.
func sparkLine(gtx C, vals []int, col color.NRGBA) D {
	w, h := gtx.Constraints.Max.X, gtx.Dp(28)
	if len(vals) < 2 || w <= 0 {
		return D{Size: image.Pt(w, h)}
	}
	mx := 0
	for _, v := range vals {
		mx = max(mx, v)
	}
	pt := func(i int) f32.Point {
		y := float32(h) - float32(gtx.Dp(2))
		if mx > 0 {
			y -= float32(vals[i]) / float32(mx) * float32(h-gtx.Dp(6))
		}
		return f32.Pt(float32(i)*float32(w)/float32(len(vals)-1), y)
	}
	var area clip.Path
	area.Begin(gtx.Ops)
	area.MoveTo(f32.Pt(0, float32(h)))
	for i := range vals {
		area.LineTo(pt(i))
	}
	area.LineTo(f32.Pt(float32(w), float32(h)))
	area.Close()
	paint.FillShape(gtx.Ops, alpha(col, 0x24), clip.Outline{Path: area.End()}.Op())
	var line clip.Path
	line.Begin(gtx.Ops)
	line.MoveTo(pt(0))
	for i := 1; i < len(vals); i++ {
		line.LineTo(pt(i))
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: line.End(), Width: float32(gtx.Dp(1.6))}.Op())
	return D{Size: image.Pt(w, h)}
}

// stackedBars dibuja la gráfica de actividad: por día, procesos finalizados
// (abajo, en azul) y aperturas bloqueadas (encima, en ámbar), con su eje.
func (a *App) stackedBars(gtx C, bottom, top []int, height unit.Dp) D {
	n := len(bottom)
	mx := 0
	for i := range bottom {
		mx = max(mx, bottom[i]+top[i])
	}
	scale := niceMax(mx)
	h := gtx.Dp(height)
	axisW := gtx.Dp(26)
	w := gtx.Constraints.Max.X
	// Eje Y: tope, mitad y cero.
	for i, v := range []int{scale, scale / 2, 0} {
		y := i * h / 2
		m := op.Record(gtx.Ops)
		lg := gtx
		lg.Constraints = layout.Constraints{Max: image.Pt(axisW-gtx.Dp(8), gtx.Dp(16))}
		lg.Constraints.Min.X = lg.Constraints.Max.X
		d := a.text(lg, textStyle{size: sizeXS, color: colPlaceholder, lines: 1, align: text.End}, fmt.Sprint(v))
		call := m.Stop()
		off := op.Offset(image.Pt(0, y-d.Size.Y/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		// Línea de guía.
		lineCol := colBorderSoft
		if v == 0 {
			lineCol = colBorder
		}
		fillRect(gtx, lineCol, image.Rect(axisW, y, w, y+max(1, gtx.Dp(1))), 0)
	}
	plotW := w - axisW
	if n == 0 || plotW <= 0 {
		return D{Size: image.Pt(w, h)}
	}
	gapPx := gtx.Dp(5)
	if n <= 7 {
		gapPx = gtx.Dp(18)
	}
	bw := (plotW - gapPx*(n-1)) / n
	if bw < 2 {
		bw, gapPx = 2, max(0, (plotW-2*n)/max(1, n-1))
	}
	rad := min(gtx.Dp(3), bw/2)
	for i := 0; i < n; i++ {
		x := axisW + i*(bw+gapPx)
		hb := h * bottom[i] / scale
		ht := h * top[i] / scale
		if hb > 0 {
			fillRect(gtx, colAccent, image.Rect(x, h-hb, x+bw, h), rad)
		}
		if ht > 0 {
			y1 := h - hb
			if hb > 0 {
				y1 -= gtx.Dp(2)
			}
			fillRect(gtx, colWarning, image.Rect(x, y1-ht, x+bw, y1), rad)
		}
	}
	return D{Size: image.Pt(w, h+max(1, gtx.Dp(1)))}
}

// ---------------------------------------------------------------------------
// Monogramas e iconos de app

var monoGradients = [][2]color.NRGBA{
	{rgb(0x7c5cff), rgb(0x4c8dff)},
	{rgb(0x2f9e8f), rgb(0x3fb68b)},
	{rgb(0xf0616d), rgb(0xe0864a)},
	{rgb(0xe5a54b), rgb(0xd9734a)},
	{rgb(0x4c8dff), rgb(0x38b2d8)},
	{rgb(0x8b7cf6), rgb(0xc86dd7)},
}

// initial devuelve la primera letra o cifra del nombre, en mayúscula.
func initial(name string) string {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

// monoGradient elige un degradado a partir del nombre (siempre el mismo).
func monoGradient(name string) [2]color.NRGBA {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	return monoGradients[h.Sum32()%uint32(len(monoGradients))]
}

// monogram dibuja la tesela con la inicial de la app y su degradado.
func (a *App) monogram(gtx C, name string, size unit.Dp) D {
	px := gtx.Dp(size)
	g := monoGradient(name)
	r := image.Rect(0, 0, px, px)
	st := clip.UniformRRect(r, px*26/100).Push(gtx.Ops)
	paint.LinearGradientOp{Stop1: f32.Pt(0, 0), Color1: g[0], Stop2: f32.Pt(float32(px), float32(px)), Color2: g[1]}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	st.Pop()
	m := op.Record(gtx.Ops)
	lg := gtx
	lg.Constraints = layout.Exact(image.Pt(px, px))
	sz := unit.Sp(float32(size) * 0.42)
	d := layout.Center.Layout(lg, func(gtx C) D {
		return a.text(gtx, textStyle{size: sz, color: colOnAccent, weight: font.Bold, lines: 1}, initial(name))
	})
	call := m.Stop()
	call.Add(gtx.Ops)
	_ = d
	return D{Size: image.Pt(px, px)}
}

// ---------------------------------------------------------------------------
// Controles pequeños

// chip es una etiqueta de estado con punto delante.
func (a *App) chip(gtx C, s string, col color.NRGBA) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D {
			sz := gtx.Constraints.Min
			fillRect(gtx, alpha(col, 0x26), image.Rectangle{Max: sz}, sz.Y/2)
			return D{Size: sz}
		},
		func(gtx C) D {
			return layout.Inset{Top: 3, Bottom: 3, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return dot(gtx, col, 6) }),
					layout.Rigid(spacer(6, 0)),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: col, weight: font.SemiBold, lines: 1}, s)
					}),
				)
			})
		})
}

// legend es un cuadradito de color con su texto.
func (a *App) legend(col color.NRGBA, s string) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				sz := gtx.Dp(10)
				fillRect(gtx, col, image.Rect(0, 0, sz, sz), gtx.Dp(3))
				return D{Size: image.Pt(sz, sz)}
			}),
			layout.Rigid(spacer(6, 0)),
			layout.Rigid(a.label(s, sizeSmall, colMuted)),
		)
	}
}

// iconTile es un icono dentro de un cuadrado tintado del mismo color.
func iconTile(ic iconName, col color.NRGBA, box, icon unit.Dp) layout.Widget {
	return func(gtx C) D {
		px := gtx.Dp(box)
		fillRect(gtx, alpha(col, 0x24), image.Rect(0, 0, px, px), px/4)
		ip := gtx.Dp(icon)
		off := op.Offset(image.Pt((px-ip)/2, (px-ip)/2)).Push(gtx.Ops)
		drawIcon(gtx, ic, icon, col)
		off.Pop()
		return D{Size: image.Pt(px, px)}
	}
}

// tintedPanel es un panel con un degradado suave del color de estado en la
// esquina superior izquierda (la portada de Inicio).
func tintedPanel(gtx C, tone color.NRGBA, radius unit.Dp, pad unit.Dp, w layout.Widget) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D {
			sz := gtx.Constraints.Min
			rad := gtx.Dp(radius)
			r := image.Rectangle{Max: sz}
			fillRect(gtx, colSurface, r, rad)
			st := clip.UniformRRect(r, rad).Push(gtx.Ops)
			paint.LinearGradientOp{
				Stop1: f32.Pt(0, 0), Color1: alpha(tone, 0x18),
				Stop2: f32.Pt(float32(sz.X)*0.55, float32(sz.Y)*0.9), Color2: alpha(tone, 0),
			}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			st.Pop()
			strokeRect(gtx, alpha(tone, 0x48), r, rad, max(1, gtx.Dp(1)))
			return D{Size: sz}
		},
		func(gtx C) D { return layout.UniformInset(pad).Layout(gtx, w) })
}
