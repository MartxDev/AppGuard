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

// Paleta "grafito": negros y grises neutros (sin tinte azul), con el gris
// plata como acento y colores de estado sobrios.
var (
	colBg           = rgb(0x131313) // fondo del contenido
	colSurface      = rgb(0x191919) // paneles, barra lateral, tarjetas
	colChrome       = rgb(0x0c0c0c) // barra de título y de estado
	colElevated     = rgb(0x1c1c1c) // diálogos, paleta, toasts
	colBorder       = rgb(0x2c2c2c)
	colBorderSoft   = rgb(0x222222)
	colElement      = rgb(0x1d1d1d) // botones y campos de texto
	colHover        = rgb(0x262626)
	colSelected     = rgb(0x2e2e2e)
	colText         = rgb(0xe8e8e8)
	colMuted        = rgb(0xa3a3a3)
	colPlaceholder  = rgb(0x6b6b6b)
	colAccent       = rgb(0xd6d6d6) // gris plata: botón principal, interruptores
	colAccentHover  = rgb(0xf0f0f0)
	colAccentStrong = rgb(0xffffff)
	colOnAccent     = rgb(0x111111) // texto e iconos sobre el acento
	colLog          = rgb(0x0e0e0e) // fondo de los registros
	colSuccess      = rgb(0x8fbf7a)
	colWarning      = rgb(0xd9b46c)
	colError        = rgb(0xe0676b)
	colInfo         = rgb(0x8fa6c4) // gris acero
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
	th.Palette = material.Palette{Bg: colBg, Fg: colText, ContrastBg: colAccent, ContrastFg: rgb(0x14171c)}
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
			{"segoeuii.ttf", faceUI, font.Normal, font.Italic},
			{"seguisym.ttf", "Symbols", font.Normal, font.Regular}, // reserva para ✓, →…
		}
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
	// la principal; si las hay, solo cubre glifos que falten.
	hasUI, hasMono := false, false
	for _, f := range out {
		hasUI = hasUI || f.Font.Typeface == faceUI
		hasMono = hasMono || f.Font.Typeface == faceMono
	}
	for _, f := range gofont.Collection() {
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
