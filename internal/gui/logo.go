package gui

import (
	"image"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"appguard/internal/brand"
)

// drawLogo dibuja el logo vectorial de AppGuard (misma geometría que el .ico).
func drawLogo(gtx layout.Context, size unit.Dp) layout.Dimensions {
	px := gtx.Dp(size)
	s := float32(px)
	pt := func(p brand.Pt) f32.Point { return f32.Pt(float32(p.X)*s, float32(p.Y)*s) }
	for _, l := range brand.Logo(px >= 40) {
		var p clip.Path
		p.Begin(gtx.Ops)
		for _, sp := range l.Paths {
			p.MoveTo(pt(sp.Start))
			for _, sg := range sp.Segs {
				p.CubeTo(pt(sg.C1), pt(sg.C2), pt(sg.To))
			}
			p.Close()
		}
		st := clip.Outline{Path: p.End()}.Op().Push(gtx.Ops)
		if l.Paint.Solid() {
			paint.ColorOp{Color: l.Paint.From}.Add(gtx.Ops)
		} else {
			paint.LinearGradientOp{
				Stop1: pt(l.Paint.A), Color1: l.Paint.From,
				Stop2: pt(l.Paint.B), Color2: l.Paint.To,
			}.Add(gtx.Ops)
		}
		paint.PaintOp{}.Add(gtx.Ops)
		st.Pop()
	}
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func logoW(size unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return drawLogo(gtx, size) }
}
