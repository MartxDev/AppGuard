package gui

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Iconos de línea en una rejilla de 24×24 (estilo Lucide, el de Zed). Cada
// icono es una lista de órdenes absolutas separadas por espacios:
//
//	M x y   mover        L x y   línea       H x / V y   horizontal / vertical
//	C x1 y1 x2 y2 x y    curva cúbica        Z  cerrar
//	O cx cy r            círculo completo
//	A cx cy r a0 a1      arco (grados, sentido horario desde las 3)
type iconName string

const (
	icHome        iconName = "M3 10 L12 3 L21 10 L21 21 L15 21 L15 14 L9 14 L9 21 L3 21 Z"
	icShield      iconName = "M12 22 C16.5 20 20 16.5 20 12 L20 5 L12 2 L4 5 L4 12 C4 16.5 7.5 20 12 22 Z M9 12 L11 14 L15 10"
	icBan         iconName = "O 12 12 10 M4.9 4.9 L19.1 19.1"
	icTrash       iconName = "M3 6 H21 M19 6 V20 C19 21 18 22 17 22 H7 C6 22 5 21 5 20 V6 M8 6 V4 C8 3 9 2 10 2 H14 C15 2 16 3 16 4 V6 M10 11 V17 M14 11 V17"
	icActivity    iconName = "M22 12 H18 L15 21 L9 3 L6 12 H2"
	icSliders     iconName = "M21 4 H14 M10 4 H3 M21 12 H12 M8 12 H3 M21 20 H16 M12 20 H3 M14 2 V6 M8 10 V14 M16 18 V22"
	icSearch      iconName = "O 11 11 7.5 M21 21 L16.3 16.3"
	icPlus        iconName = "M5 12 H19 M12 5 V19"
	icCheck       iconName = "M20 6 L9 17 L4 12"
	icX           iconName = "M18 6 L6 18 M6 6 L18 18"
	icChevR       iconName = "M9 18 L15 12 L9 6"
	icChevL       iconName = "M15 18 L9 12 L15 6"
	icChevD       iconName = "M6 9 L12 15 L18 9"
	icPlay        iconName = "M6 3 L20 12 L6 21 Z"
	icPause       iconName = "M9 4 V20 M15 4 V20"
	icRefresh     iconName = "A 12 12 9 180 315 M21 3 V8 H16 A 12 12 9 0 135 M8 16 H3 V21"
	icBell        iconName = "M6 8 C6 4.7 8.7 2 12 2 C15.3 2 18 4.7 18 8 C18 15 21 17 21 17 H3 C3 17 6 15 6 8 Z M10.3 21 C10.8 21.9 13.2 21.9 13.7 21"
	icBellOff     iconName = "M8.7 3.2 C9.6 2.4 10.8 2 12 2 C15.3 2 18 4.7 18 8 C18 11.5 18.8 13.8 19.6 15.2 M17 17 H3 C3 17 6 15 6 8 C6 7.4 6.1 6.8 6.3 6.3 M10.3 21 C10.8 21.9 13.2 21.9 13.7 21 M2 2 L22 22"
	icPackage     iconName = "M21 16 V8 L12 3 L3 8 V16 L12 21 Z M3.3 7 L12 12 L20.7 7 M12 21.5 V12 M7.5 5.5 L16.5 10.5"
	icCPU         iconName = "M6 4 H18 C19 4 20 5 20 6 V18 C20 19 19 20 18 20 H6 C5 20 4 19 4 18 V6 C4 5 5 4 6 4 Z M9 9 H15 V15 H9 Z M9 1 V4 M15 1 V4 M9 20 V23 M15 20 V23 M20 9 H23 M20 15 H23 M1 9 H4 M1 15 H4"
	icCode        iconName = "M16 18 L22 12 L16 6 M8 6 L2 12 L8 18"
	icFolder      iconName = "M4 20 H20 C21 20 22 19 22 18 V8 C22 7 21 6 20 6 H12 L10 4 H4 C3 4 2 5 2 6 V18 C2 19 3 20 4 20 Z"
	icAlert       iconName = "M10.3 3.9 L1.8 18 C1.2 19 1.9 20.5 3.1 20.5 H20.9 C22.1 20.5 22.8 19 22.2 18 L13.7 3.9 C13 2.7 11 2.7 10.3 3.9 Z M12 9 V13 M12 16.6 V17.4"
	icInfo        iconName = "O 12 12 10 M12 16 V11 M12 7.6 V8.4"
	icPower       iconName = "M12 2 V12 A 12 13 8.5 -55 235"
	icTerminal    iconName = "M4 17 L10 11 L4 5 M12 19 H20"
	icExternal    iconName = "M15 3 H21 V9 M10 14 L21 3 M18 13 V19 C18 20 17 21 16 21 H5 C4 21 3 20 3 19 V8 C3 7 4 6 5 6 H11"
	icDownload    iconName = "M21 15 V19 C21 20 20 21 19 21 H5 C4 21 3 20 3 19 V15 M7 10 L12 15 L17 10 M12 15 V3"
	icEye         iconName = "M2 12 C2 12 5 5 12 5 C19 5 22 12 22 12 C22 12 19 19 12 19 C5 19 2 12 2 12 Z O 12 12 3"
	icFile        iconName = "M14 2 H6 C5 2 4 3 4 4 V20 C4 21 5 22 6 22 H18 C19 22 20 21 20 20 V8 Z M14 2 V8 H20 M16 13 H8 M16 17 H8 M10 9 H8"
	icUnlock      iconName = "M5 11 H19 C20 11 21 12 21 13 V20 C21 21 20 22 19 22 H5 C4 22 3 21 3 20 V13 C3 12 4 11 5 11 Z M7 11 V7 C7 4.2 9.2 2 12 2 C14.4 2 16.4 3.7 16.9 6"
	icEdit        iconName = "M17 3 L21 7 L8 20 H4 V16 Z M14 6 L18 10"
	icArrowL      iconName = "M19 12 H5 M12 19 L5 12 L12 5"
	icMonitor     iconName = "M4 3 H20 C21 3 22 4 22 5 V15 C22 16 21 17 20 17 H4 C3 17 2 16 2 15 V5 C2 4 3 3 4 3 Z M8 21 H16 M12 17 V21"
	icKey         iconName = "O 7.5 15.5 5.5 M11.4 11.6 L21 2 M15.5 7.5 L18.5 10.5 M18.5 5 L21 7.5"
	icLayers      iconName = "M12 2 L2 7 L12 12 L22 7 Z M2 17 L12 22 L22 17 M2 12 L12 17 L22 12"
	icCommand     iconName = "M15 6 V18 M9 6 V18 M6 9 H18 M6 15 H18"
	icClock       iconName = "O 12 12 10 M12 6 V12 L16 14"
	icZap         iconName = "M13 2 L3 14 H12 L11 22 L21 10 H12 Z"
	icList        iconName = "M8 6 H21 M8 12 H21 M8 18 H21 M3 6 H4 M3 12 H4 M3 18 H4"
	icBars        iconName = "M12 20 V10 M18 20 V4 M6 20 V16"
	icDrive       iconName = "M22 12 H2 M5.5 5 L2 12 V18 C2 19 3 20 4 20 H20 C21 20 22 19 22 18 V12 L18.5 5 C18.2 4.4 17.5 4 16.8 4 H7.2 C6.5 4 5.8 4.4 5.5 5 Z M6 16 H6.5 M10 16 H10.5"
	icUpload      iconName = "M21 15 V19 C21 20 20 21 19 21 H5 C4 21 3 20 3 19 V15 M17 8 L12 3 L7 8 M12 3 V15"
	icUndo        iconName = "M3 7 V13 H9 M3 13 C5.5 8 9 6 13 6 C17.4 6 21 9.6 21 14 C21 18.4 17.4 22 13 22"
	icBook        iconName = "M4 19.5 C4 18.1 5.1 17 6.5 17 H20 V2 H6.5 C5.1 2 4 3.1 4 4.5 Z M4 19.5 C4 20.9 5.1 22 6.5 22 H20 V17"
	icShieldShape iconName = "M12 22 C16.5 20 20 16.5 20 12 L20 5 L12 2 L4 5 L4 12 C4 16.5 7.5 20 12 22 Z"
	icShieldOK    iconName = "M8.5 12.5 L11 15 L15.5 10"
	icShieldBang  iconName = "M12 8 V13 M12 16.4 V16.6"
	icShieldPause iconName = "M10 9 V15 M14 9 V15"
	icLogOut      iconName = "M9 21 H5 C4 21 3 20 3 19 V5 C3 4 4 3 5 3 H9 M16 17 L21 12 L16 7 M21 12 H9"
	icImage       iconName = "M5 3 H19 C20 3 21 4 21 5 V19 C21 20 20 21 19 21 H5 C4 21 3 20 3 19 V5 C3 4 4 3 5 3 Z M21 15 L16 10 L5 21 O 8.5 8.5 1.5"
	icGlobe       iconName = "O 12 12 10 M2 12 H22 M12 2 C15 5 16 8.5 16 12 C16 15.5 15 19 12 22 C9 19 8 15.5 8 12 C8 8.5 9 5 12 2 Z"
	icGrid        iconName = "M3 3 H10 V10 H3 Z M14 3 H21 V10 H14 Z M14 14 H21 V21 H14 Z M3 14 H10 V21 H3 Z"
	icCopy        iconName = "M9 9 H20 V20 H9 Z M5 15 H4 C3.5 15 3 14.5 3 14 V4 C3 3.5 3.5 3 4 3 H14 C14.5 3 15 3.5 15 4 V5"
	icDocker      iconName = "M2 13 H19.5 C20.7 13 21.8 12.2 22 11 M3 13 C3.3 17 6.5 20 11.5 20 C17.5 20 20.5 16.5 21.5 13 M5 9.5 H8 V13 H5 Z M8 9.5 H11 V13 H8 Z M11 9.5 H14 V13 H11 Z M8 6 H11 V9.5 H8 Z M11 6 H14 V9.5 H11 Z"
	icMoon        iconName = "M20 14.5 C18.9 18.3 15.4 21 11.3 21 C6.2 21 2 16.8 2 11.7 C2 7.6 4.7 4.1 8.5 3 C7.9 4.2 7.6 5.6 7.6 7 C7.6 12.2 11.8 16.4 17 16.4 C18.1 16.4 19.1 16.2 20 15.9 Z"
	icArchive     iconName = "M3 3 H21 V8 H3 Z M5 8 V19 C5 20 6 21 7 21 H17 C18 21 19 20 19 19 V8 M10 12 H14"
	icMove        iconName = "M5 12 H19 M14 7 L19 12 L14 17 M3 5 V19"
)

type iconCmd struct {
	op   byte
	args []float32
}

var (
	iconCacheMu sync.Mutex
	iconCache   = map[iconName][]iconCmd{}
)

func parseIcon(n iconName) []iconCmd {
	iconCacheMu.Lock()
	defer iconCacheMu.Unlock()
	if c, ok := iconCache[n]; ok {
		return c
	}
	var cmds []iconCmd
	for _, tok := range strings.Fields(string(n)) {
		// La orden puede ir sola ("M") o pegada al primer número ("M3").
		if strings.IndexByte("MLHVCZOA", tok[0]) >= 0 {
			cmds = append(cmds, iconCmd{op: tok[0]})
			tok = tok[1:]
			if tok == "" {
				continue
			}
		}
		v, err := strconv.ParseFloat(tok, 32)
		if err == nil && len(cmds) > 0 {
			cmds[len(cmds)-1].args = append(cmds[len(cmds)-1].args, float32(v))
		}
	}
	iconCache[n] = cmds
	return cmds
}

// drawIcon dibuja un icono de tamaño size en la esquina superior izquierda.
func drawIcon(gtx layout.Context, n iconName, size unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(size)
	s := float32(px) / 24
	w := 1.8 * s
	if w < 1.25 {
		w = 1.25
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: iconPath(gtx, n, s), Width: w}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// drawIconWidth dibuja un icono con el grosor de trazo indicado (en unidades
// de la rejilla de 24).
func drawIconWidth(gtx layout.Context, n iconName, size unit.Dp, col color.NRGBA, width float32) layout.Dimensions {
	px := gtx.Dp(size)
	s := float32(px) / 24
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: iconPath(gtx, n, s), Width: width * s}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// fillIcon rellena la forma de un icono cerrado (p. ej. el escudo).
func fillIcon(gtx layout.Context, n iconName, size unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(size)
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: iconPath(gtx, n, float32(px)/24)}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// iconPath construye el trazado de un icono a la escala s.
func iconPath(gtx layout.Context, n iconName, s float32) clip.PathSpec {
	var p clip.Path
	p.Begin(gtx.Ops)
	pt := func(x, y float32) f32.Point { return f32.Pt(x*s, y*s) }
	var cur, start f32.Point
	for _, c := range parseIcon(n) {
		a := c.args
		switch c.op {
		case 'M':
			for i := 0; i+1 < len(a); i += 2 {
				cur = pt(a[i], a[i+1])
				if i == 0 {
					p.MoveTo(cur)
					start = cur
				} else {
					p.LineTo(cur)
				}
			}
		case 'L':
			for i := 0; i+1 < len(a); i += 2 {
				cur = pt(a[i], a[i+1])
				p.LineTo(cur)
			}
		case 'H':
			for _, x := range a {
				cur = f32.Pt(x*s, cur.Y)
				p.LineTo(cur)
			}
		case 'V':
			for _, y := range a {
				cur = f32.Pt(cur.X, y*s)
				p.LineTo(cur)
			}
		case 'C':
			for i := 0; i+5 < len(a); i += 6 {
				cur = pt(a[i+4], a[i+5])
				p.CubeTo(pt(a[i], a[i+1]), pt(a[i+2], a[i+3]), cur)
			}
		case 'Z':
			p.LineTo(start)
			cur = start
		case 'O':
			if len(a) == 3 {
				c := pt(a[0], a[1])
				r := a[2] * s
				p.MoveTo(f32.Pt(c.X+r, c.Y))
				p.ArcTo(c, c, 2*math.Pi)
				cur = f32.Pt(c.X+r, c.Y)
			}
		case 'A':
			if len(a) == 5 {
				c := pt(a[0], a[1])
				r := a[2] * s
				a0 := float64(a[3]) * math.Pi / 180
				a1 := float64(a[4]) * math.Pi / 180
				p.MoveTo(f32.Pt(c.X+r*float32(math.Cos(a0)), c.Y+r*float32(math.Sin(a0))))
				p.ArcTo(c, c, float32(a1-a0))
				cur = f32.Pt(c.X+r*float32(math.Cos(a1)), c.Y+r*float32(math.Sin(a1)))
			}
		}
	}
	return p.End()
}

// iconW devuelve el icono como widget.
func iconW(n iconName, size unit.Dp, col color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return drawIcon(gtx, n, size, col) }
}
