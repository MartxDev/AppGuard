package gui

import (
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// Paleta: grafito oscuro con el azul del escudo como acento y un color por
// estado (correcto, aviso, peligro, informativo).
var (
	colBg           = rgb(0x111214) // fondo del contenido
	colSurface      = rgb(0x17181b) // tarjetas y paneles
	colChrome       = rgb(0x0c0d0f) // barra de título, lateral y barra de estado
	colElevated     = rgb(0x1d1f23) // diálogos, paleta, toasts
	colBorder       = rgb(0x26282d)
	colBorderSoft   = rgb(0x1f2125)
	colBorderStrong = rgb(0x33363c) // borde de botones y campos
	colElement      = rgb(0x1d1f23) // botones y campos de texto
	colHover        = rgb(0x23252a)
	colSelected     = rgb(0x2a2d33)
	colText         = rgb(0xecedee)
	colMuted        = rgb(0xa9adb4)
	colPlaceholder  = rgb(0x8a8f98)
	colAccent       = rgb(0x4c8dff) // azul del escudo: acción principal, foco
	colAccentHover  = rgb(0x6aa1ff)
	colAccentStrong = rgb(0x3a78e6)
	colAccentText   = rgb(0x8ab4ff) // enlaces y texto azul sobre fondo oscuro
	colOnAccent     = rgb(0xffffff) // texto e iconos sobre el acento
	colLog          = rgb(0x0e0f11) // fondo de los registros
	colSuccess      = rgb(0x3fb68b)
	colWarning      = rgb(0xe5a54b)
	colError        = rgb(0xf0616d)
	colInfo         = rgb(0x8b7cf6)
	colShadow       = color.NRGBA{A: 0xa0}
	colScrim        = color.NRGBA{A: 0xb0}
)

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// Tipografía.
const (
	faceUI   = font.Typeface("UI")
	faceMono = font.Typeface("Mono")
)

var (
	sizeXS    = unit.Sp(11)
	sizeSmall = unit.Sp(12)
	sizeBody  = unit.Sp(13)
	sizeLarge = unit.Sp(15)
	sizeH2    = unit.Sp(18)
	sizeH1    = unit.Sp(24)
	sizeHero  = unit.Sp(30)
)

// newTheme crea el tema con las fuentes del sistema (Segoe UI y Cascadia
// Mono/Consolas en Windows) y Go Font como reserva para cualquier glifo.
func newTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(loadFonts()))
	th.Face = faceUI
	th.TextSize = sizeBody
	th.Palette = material.Palette{Bg: colBg, Fg: colText, ContrastBg: colAccent, ContrastFg: colOnAccent}
	return th
}

type fontFile struct {
	file   string
	face   font.Typeface
	weight font.Weight
	style  font.Style
}

func loadFonts() []font.FontFace {
	var out []font.FontFace
	if runtime.GOOS == "windows" {
		dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
		if os.Getenv("WINDIR") == "" {
			dir = `C:\Windows\Fonts`
		}
		files := []fontFile{
			{"segoeui.ttf", faceUI, font.Normal, font.Regular},
			{"seguisb.ttf", faceUI, font.SemiBold, font.Regular},
			{"segoeuib.ttf", faceUI, font.Bold, font.Regular},
		}
		// Sin cursiva ni Segoe UI Symbol: no se usan y cada fuente cargada
		// ocupa varios MB en memoria (se analizan todos sus glifos). ✓ y ✗
		// se sustituyen al dibujar (ver glyphSafe).
		mono := []fontFile{{"CascadiaMono.ttf", faceMono, font.Normal, font.Regular}, {"consola.ttf", faceMono, font.Normal, font.Regular}}
		for _, f := range files {
			out = append(out, parseFont(filepath.Join(dir, f.file), f)...)
		}
		for _, f := range mono {
			if ff := parseFont(filepath.Join(dir, f.file), f); len(ff) > 0 {
				out = append(out, ff...)
				break
			}
		}
	}
	// Reserva: Go Font (embebida). Si no hay fuentes del sistema, pasa a ser
	// la principal (toda la familia); si las hay, basta su variante normal
	// para los glifos que falten.
	hasUI, hasMono := false, false
	for _, f := range out {
		hasUI = hasUI || f.Font.Typeface == faceUI
		hasMono = hasMono || f.Font.Typeface == faceMono
	}
	fallback := gofont.Regular()
	if !hasUI || !hasMono {
		fallback = gofont.Collection()
	}
	for _, f := range fallback {
		fam := string(f.Font.Typeface)
		if strings.Contains(fam, "Smallcaps") {
			continue
		}
		mono := strings.Contains(fam, "Mono")
		switch {
		case mono && !hasMono:
			f.Font.Typeface = faceMono
		case !mono && !hasUI:
			f.Font.Typeface = faceUI
		default:
			f.Font.Typeface = "GoFallback"
		}
		out = append(out, f)
	}
	return out
}

func parseFont(path string, f fontFile) []font.FontFace {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	faces, err := opentype.ParseCollection(b)
	if err != nil || len(faces) == 0 {
		return nil
	}
	ff := faces[0]
	ff.Font = font.Font{Typeface: f.face, Weight: f.weight, Style: f.style}
	return []font.FontFace{ff}
}

// colorName permite pasar colores semánticos sin repetir la paleta.
type colorName int

const (
	cnMuted colorName = iota
	cnSuccess
	cnWarning
	cnError
	cnAccent
	cnText
)

func (c colorName) c() color.NRGBA {
	switch c {
	case cnSuccess:
		return colSuccess
	case cnWarning:
		return colWarning
	case cnError:
		return colError
	case cnAccent:
		return colAccent
	case cnText:
		return colText
	}
	return colMuted
}

// glyphSafe cambia los signos que no tienen las fuentes cargadas: ✓ solo
// existe en la monoespaciada y ✗ en ninguna.
func glyphSafe(s string, mono bool) string {
	if !strings.ContainsAny(s, "✓✗") {
		return s
	}
	if mono {
		return strings.ReplaceAll(s, "✗", "×")
	}
	return glyphReplacer.Replace(s)
}

var glyphReplacer = strings.NewReplacer("✓ ", "", "✓", "", "✗", "×")
