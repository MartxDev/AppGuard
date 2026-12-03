package brand

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	for _, sz := range []int{16, 48, 256} {
		img := Render(sz)
		// El centro del escudo es la señal blanca; las esquinas, transparentes.
		if a := img.NRGBAAt(0, 0).A; a != 0 {
			t.Fatalf("%d: esquina no transparente (%d)", sz, a)
		}
		c := img.NRGBAAt(int(GlyphCenter.X*float64(sz)), int(GlyphCenter.Y*float64(sz)))
		if c.A < 250 || c.R < 200 || c.G < 200 {
			t.Fatalf("%d: el centro debería ser blanco: %+v", sz, c)
		}
		// Un punto del escudo fuera de la señal es azul.
		p := img.NRGBAAt(sz/2, int(0.16*float64(sz)))
		if p.A < 250 || p.B < 200 || p.R > 160 {
			t.Fatalf("%d: el escudo debería ser azul: %+v", sz, p)
		}
	}
}

func TestICO(t *testing.T) {
	b, err := ICO()
	if err != nil {
		t.Fatal(err)
	}
	var hdr [3]uint16
	if err := binary.Read(bytes.NewReader(b), binary.LittleEndian, &hdr); err != nil {
		t.Fatal(err)
	}
	if hdr[0] != 0 || hdr[1] != 1 || int(hdr[2]) != len(IconSizes) {
		t.Fatalf("cabecera ICO: %v", hdr)
	}
}

func TestSVG(t *testing.T) {
	s := SVG(256)
	if !strings.HasPrefix(s, "<svg") || strings.Count(s, "<path") != len(Logo(true)) {
		t.Fatal(s)
	}
}
