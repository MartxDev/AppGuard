package brand

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"

	"golang.org/x/image/vector"
)

// gradient es una imagen infinita con un degradado lineal (en píxeles).
type gradient struct {
	from, to color.NRGBA
	ax, ay   float64
	dx, dy   float64
	len2     float64
}

func newGradient(p Paint, size float64) image.Image {
	if p.Solid() {
		return image.NewUniform(p.From)
	}
	g := &gradient{from: p.From, to: p.To, ax: p.A.X * size, ay: p.A.Y * size}
	g.dx, g.dy = (p.B.X-p.A.X)*size, (p.B.Y-p.A.Y)*size
	g.len2 = g.dx*g.dx + g.dy*g.dy
	return g
}

func (g *gradient) ColorModel() color.Model { return color.NRGBAModel }
func (g *gradient) Bounds() image.Rectangle {
	return image.Rect(-1e9, -1e9, 1e9, 1e9)
}
func (g *gradient) At(x, y int) color.Color {
	t := ((float64(x)+0.5-g.ax)*g.dx + (float64(y)+0.5-g.ay)*g.dy) / g.len2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	mix := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }
	return color.NRGBA{mix(g.from.R, g.to.R), mix(g.from.G, g.to.G), mix(g.from.B, g.to.B), mix(g.from.A, g.to.A)}
}

// Render dibuja el logo en una imagen cuadrada de size píxeles con antialias.
func Render(size int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	// Margen: el escudo ocupa casi todo el lienzo, como los iconos de Windows.
	pad := 0.02 * s
	if size <= 24 {
		pad = 0
	}
	sc := s - 2*pad
	tr := func(p Pt) (float32, float32) { return float32(pad + p.X*sc), float32(pad + p.Y*sc) }
	for _, l := range Logo(size >= 40) {
		r := vector.NewRasterizer(size, size)
		r.DrawOp = draw.Over
		for _, sp := range l.Paths {
			r.MoveTo(tr(sp.Start))
			for _, sg := range sp.Segs {
				x1, y1 := tr(sg.C1)
				x2, y2 := tr(sg.C2)
				x3, y3 := tr(sg.To)
				r.CubeTo(x1, y1, x2, y2, x3, y3)
			}
			r.ClosePath()
		}
		p := l.Paint
		p.A = Pt{(pad + p.A.X*sc) / s, (pad + p.A.Y*sc) / s}
		p.B = Pt{(pad + p.B.X*sc) / s, (pad + p.B.Y*sc) / s}
		r.Draw(dst, dst.Bounds(), newGradient(p, s), image.Point{})
	}
	return dst
}

// IconSizes son los tamaños que incluye el .ico.
var IconSizes = []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}

// ICO genera un archivo .ico con PNG embebidos (Windows Vista o posterior).
func ICO() ([]byte, error) {
	type entry struct {
		size int
		data []byte
	}
	var es []entry
	for _, sz := range IconSizes {
		var b bytes.Buffer
		if err := png.Encode(&b, Render(sz)); err != nil {
			return nil, err
		}
		es = append(es, entry{sz, b.Bytes()})
	}
	var out bytes.Buffer
	w := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	w(uint16(0))
	w(uint16(1))
	w(uint16(len(es)))
	off := 6 + 16*len(es)
	for _, e := range es {
		d := uint8(e.size)
		if e.size >= 256 {
			d = 0
		}
		w(d)
		w(d)
		w(uint8(0))
		w(uint8(0))
		w(uint16(1))
		w(uint16(32))
		w(uint32(len(e.data)))
		w(uint32(off))
		off += len(e.data)
	}
	for _, e := range es {
		out.Write(e.data)
	}
	return out.Bytes(), nil
}

// SVG devuelve el logo en SVG (para la documentación).
func SVG(size int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 1 1">`+"\n", size, size)
	b.WriteString("  <defs>\n")
	layers := Logo(true)
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	op := func(c color.NRGBA) string { return fmt.Sprintf("%.3f", float64(c.A)/255) }
	for i, l := range layers {
		if l.Paint.Solid() {
			continue
		}
		p := l.Paint
		fmt.Fprintf(&b, `    <linearGradient id="g%d" gradientUnits="userSpaceOnUse" x1="%.4f" y1="%.4f" x2="%.4f" y2="%.4f">`+"\n", i, p.A.X, p.A.Y, p.B.X, p.B.Y)
		fmt.Fprintf(&b, `      <stop offset="0" stop-color="%s" stop-opacity="%s"/>`+"\n", hex(p.From), op(p.From))
		fmt.Fprintf(&b, `      <stop offset="1" stop-color="%s" stop-opacity="%s"/>`+"\n", hex(p.To), op(p.To))
		b.WriteString("    </linearGradient>\n")
	}
	b.WriteString("  </defs>\n")
	for i, l := range layers {
		var d strings.Builder
		for _, sp := range l.Paths {
			fmt.Fprintf(&d, "M%.4f %.4f", sp.Start.X, sp.Start.Y)
			for _, s := range sp.Segs {
				fmt.Fprintf(&d, "C%.4f %.4f %.4f %.4f %.4f %.4f", s.C1.X, s.C1.Y, s.C2.X, s.C2.Y, s.To.X, s.To.Y)
			}
			d.WriteString("Z")
		}
		fill := fmt.Sprintf(`fill="%s" fill-opacity="%s"`, hex(l.Paint.From), op(l.Paint.From))
		if !l.Paint.Solid() {
			fill = fmt.Sprintf(`fill="url(#g%d)"`, i)
		}
		fmt.Fprintf(&b, `  <path fill-rule="nonzero" %s d="%s"/>`+"\n", fill, d.String())
	}
	b.WriteString("</svg>\n")
	return b.String()
}
