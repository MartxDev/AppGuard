// Package brand define la identidad visual de AppGuard: el logo como
// geometría vectorial (una sola fuente para el icono .ico, el SVG y el dibujo
// dentro de la interfaz) y la paleta de colores.
//
// El logo es un escudo con degradado azul-índigo y, en blanco, una señal de
// prohibido: "esta app no entra". Las coordenadas van de 0 a 1 en un lienzo
// cuadrado; los renderizadores las escalan al tamaño que necesiten.
package brand

import (
	"image/color"
	"math"
)

// Name es el nombre del producto.
const Name = "AppGuard"

// Tagline describe el producto en una línea.
const Tagline = "Bloquea, desinstala y vigila apps intrusivas"

// Pt es un punto en coordenadas normalizadas (0..1).
type Pt struct{ X, Y float64 }

// Seg es un tramo cúbico: desde el punto anterior hasta To con controles C1 y C2.
type Seg struct{ C1, C2, To Pt }

// SubPath es un contorno cerrado.
type SubPath struct {
	Start Pt
	Segs  []Seg
}

// Paint es un color sólido (From==To) o un degradado lineal de A a B.
type Paint struct {
	From, To color.NRGBA
	A, B     Pt
}

// Solid indica si es un color plano.
func (p Paint) Solid() bool { return p.From == p.To }

// Layer es una forma rellena. Los subcontornos interiores se definen en
// sentido contrario al exterior, así que el resultado es el mismo con la
// regla nonzero o even-odd.
type Layer struct {
	Paths []SubPath
	Paint Paint
}

// Colores de la marca.
var (
	ShieldTop    = color.NRGBA{R: 0x7c, G: 0xb6, B: 0xff, A: 0xff}
	ShieldBottom = color.NRGBA{R: 0x45, G: 0x5c, B: 0xf0, A: 0xff}
	Glyph        = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	Rim          = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x30}
	Shade        = color.NRGBA{R: 0x1b, G: 0x23, B: 0x7a, A: 0x55}
)

func line(a, b Pt) Seg {
	return Seg{C1: lerp(a, b, 1.0/3), C2: lerp(a, b, 2.0/3), To: b}
}

func lerp(a, b Pt, t float64) Pt { return Pt{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t} }

// shield devuelve el contorno del escudo escalado s veces respecto a su centro.
func shield(s float64) SubPath {
	c := Pt{0.5, 0.5}
	f := func(x, y float64) Pt { return Pt{c.X + (x-c.X)*s, c.Y + (y-c.Y)*s} }
	top := f(0.5, 0.055)
	rt := f(0.875, 0.175)
	rb := f(0.875, 0.47)
	bot := f(0.5, 0.955)
	lb := f(0.125, 0.47)
	lt := f(0.125, 0.175)
	return SubPath{Start: top, Segs: []Seg{
		{C1: f(0.62, 0.135), C2: f(0.745, 0.168), To: rt},
		line(rt, rb),
		{C1: f(0.875, 0.705), C2: f(0.72, 0.865), To: bot},
		{C1: f(0.28, 0.865), C2: f(0.125, 0.705), To: lb},
		line(lb, lt),
		{C1: f(0.255, 0.168), C2: f(0.38, 0.135), To: top},
	}}
}

// reverse invierte el sentido de un contorno.
func reverse(p SubPath) SubPath {
	pts := []Pt{p.Start}
	for _, s := range p.Segs {
		pts = append(pts, s.To)
	}
	out := SubPath{Start: pts[len(pts)-1]}
	for i := len(p.Segs) - 1; i >= 0; i-- {
		s := p.Segs[i]
		out.Segs = append(out.Segs, Seg{C1: s.C2, C2: s.C1, To: pts[i]})
	}
	return out
}

// circle es un círculo con cuatro cúbicas (sentido horario si cw).
func circle(c Pt, r float64, cw bool) SubPath {
	const k = 0.5522847498
	p := SubPath{Start: Pt{c.X + r, c.Y}, Segs: []Seg{
		{C1: Pt{c.X + r, c.Y + k*r}, C2: Pt{c.X + k*r, c.Y + r}, To: Pt{c.X, c.Y + r}},
		{C1: Pt{c.X - k*r, c.Y + r}, C2: Pt{c.X - r, c.Y + k*r}, To: Pt{c.X - r, c.Y}},
		{C1: Pt{c.X - r, c.Y - k*r}, C2: Pt{c.X - k*r, c.Y - r}, To: Pt{c.X, c.Y - r}},
		{C1: Pt{c.X + k*r, c.Y - r}, C2: Pt{c.X + r, c.Y - k*r}, To: Pt{c.X + r, c.Y}},
	}}
	if !cw {
		return reverse(p)
	}
	return p
}

// bar es un rectángulo de grosor w girado 45° (de arriba-izquierda a
// abajo-derecha), centrado en c y de semilongitud h.
func bar(c Pt, h, w float64) SubPath {
	d := Pt{math.Sqrt2 / 2, math.Sqrt2 / 2} // dirección
	n := Pt{-d.Y, d.X}                      // normal
	p := func(a, b float64) Pt { return Pt{c.X + d.X*a + n.X*b, c.Y + d.Y*a + n.Y*b} }
	p1, p2, p3, p4 := p(-h, -w/2), p(h, -w/2), p(h, w/2), p(-h, w/2)
	return SubPath{Start: p1, Segs: []Seg{line(p1, p2), line(p2, p3), line(p3, p4), line(p4, p1)}}
}

// GlyphCenter es el centro de la señal de prohibido.
var GlyphCenter = Pt{0.5, 0.485}

// Logo devuelve las capas del logo. Con detail=false (iconos de 16-24 px)
// se omiten los adornos y los trazos son más gruesos para que se lea bien.
func Logo(detail bool) []Layer {
	ro, ri, bw := 0.215, 0.148, 0.072
	if !detail {
		ro, ri, bw = 0.235, 0.145, 0.10
	}
	g := GlyphCenter
	layers := []Layer{{
		Paths: []SubPath{shield(1)},
		Paint: Paint{From: ShieldTop, To: ShieldBottom, A: Pt{0.3, 0.05}, B: Pt{0.7, 0.95}},
	}}
	// Mitad derecha más oscura: da volumen, como un bisel.
	sh := shield(1)
	right := SubPath{Start: sh.Start, Segs: append(append([]Seg{}, sh.Segs[:3]...), line(sh.Segs[2].To, sh.Start))}
	layers = append(layers, Layer{Paths: []SubPath{right},
		Paint: Paint{From: color.NRGBA{R: 0x10, G: 0x18, B: 0x60, A: 0x00}, To: color.NRGBA{R: 0x10, G: 0x18, B: 0x60, A: 0x38}, A: Pt{0.5, 0.2}, B: Pt{0.9, 0.8}}})
	if detail {
		// Sombra suave bajo la parte inferior y reborde interior luminoso.
		layers = append(layers,
			Layer{Paths: []SubPath{shield(1), reverse(shield(0.93))},
				Paint: Paint{From: Rim, To: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x08}, A: Pt{0.5, 0.05}, B: Pt{0.5, 0.95}}},
			Layer{Paths: []SubPath{circle(Pt{g.X + 0.012, g.Y + 0.02}, ro, true), circle(Pt{g.X + 0.012, g.Y + 0.02}, ri, false)},
				Paint: Paint{From: Shade, To: Shade}},
			Layer{Paths: []SubPath{bar(Pt{g.X + 0.012, g.Y + 0.02}, (ro+ri)/2, bw)}, Paint: Paint{From: Shade, To: Shade}},
		)
	}
	layers = append(layers,
		Layer{Paths: []SubPath{circle(g, ro, true), circle(g, ri, false)}, Paint: Paint{From: Glyph, To: Glyph}},
		Layer{Paths: []SubPath{bar(g, (ro+ri)/2, bw)}, Paint: Paint{From: Glyph, To: Glyph}},
	)
	return layers
}
