package gui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"appguard/internal/config"
	"appguard/internal/inventory"
)

// Iconos reales de las apps vigiladas. Se sacan del ejecutable (o del
// DisplayIcon de "Programas instalados") en segundo plano y se guardan como
// PNG en la carpeta de datos, para seguir mostrándolos cuando la app ya se ha
// desinstalado. Si no hay icono, se dibuja el monograma.

const appIconPx = 96 // tamaño al que se extrae y se guarda

type appIcon struct {
	op      paint.ImageOp
	size    image.Point
	ok      bool // hay imagen
	pending bool // se está buscando
	tried   bool // ya se buscó (con o sin éxito)
}

type appIcons struct {
	mu    sync.Mutex
	dir   string // "" = sin caché en disco (demo y pruebas)
	known map[string]config.Target
	m     map[string]*appIcon
	sem   chan struct{}
}

func newAppIcons(dir string) *appIcons {
	return &appIcons{dir: dir, known: map[string]config.Target{}, m: map[string]*appIcon{}, sem: make(chan struct{}, 2)}
}

// iconKey identifica la app: su ID, o el nombre si no tiene (desinstalación
// limpia de un programa que no está vigilado).
func iconKey(t config.Target) string {
	if t.ID != "" {
		return t.ID
	}
	return "n-" + safeName(t.DisplayName)
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	if b.Len() > 60 {
		return b.String()[:60]
	}
	return b.String()
}

// know registra de dónde sacar el icono de cada app.
func (s *appIcons) know(ts ...config.Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range ts {
		k := iconKey(t)
		_, had := s.known[k]
		s.known[k] = t
		// Si antes se buscó sin datos de la app, se vuelve a intentar.
		if e := s.m[k]; e != nil && !had && !e.ok && !e.pending {
			delete(s.m, k)
		}
	}
}

func (s *appIcons) path(k string) string {
	// "~…": iconos de la lista de programas, que no se guardan en disco.
	if s.dir == "" || k == "" || strings.HasPrefix(k, "~") {
		return ""
	}
	return filepath.Join(s.dir, safeName(k)+".png")
}

// preload busca ya (bloqueando) el icono de t si aún no se tiene.
func (s *appIcons) preload(t config.Target) {
	s.know(t)
	k := iconKey(t)
	s.mu.Lock()
	if s.m[k] != nil {
		s.mu.Unlock()
		return
	}
	e := &appIcon{pending: true}
	s.m[k] = e
	s.mu.Unlock()
	s.load(k, t, true, e, nil)
}

// get devuelve el icono de la clave k si ya está cargado; si no, empieza a
// buscarlo y llama a done cuando termine.
func (s *appIcons) get(k string, done func()) *appIcon {
	s.mu.Lock()
	e := s.m[k]
	if e == nil {
		e = &appIcon{pending: true}
		s.m[k] = e
		t, has := s.known[k]
		s.mu.Unlock()
		go s.load(k, t, has, e, done)
		return nil
	}
	s.mu.Unlock()
	if e.ok {
		return e
	}
	return nil
}

func (s *appIcons) load(k string, t config.Target, has bool, e *appIcon, done func()) {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()
	var img image.Image
	p := s.path(k)
	if p != "" {
		if f, err := os.Open(p); err == nil {
			img, _ = png.Decode(f)
			f.Close()
		}
	}
	if img == nil && has {
		img = extractTargetIcon(t, appIconPx)
		if img != nil && p != "" {
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
				if f, err := os.Create(p); err == nil {
					_ = png.Encode(f, img)
					f.Close()
				}
			}
		}
	}
	s.mu.Lock()
	e.pending, e.tried = false, true
	if img != nil {
		e.op = paint.NewImageOp(img)
		e.op.Filter = paint.FilterLinear
		e.size = img.Bounds().Size()
		e.ok = true
	}
	s.mu.Unlock()
	if img != nil && done != nil {
		done()
	}
}

// appIcon dibuja el icono real de la app o, si no lo hay, su monograma.
func (a *App) appIcon(gtx C, t config.Target, size unit.Dp) D {
	if a.icons != nil {
		if e := a.icons.get(iconKey(t), a.invalidate); e != nil {
			return drawAppIcon(gtx, e, size)
		}
	}
	return a.monogram(gtx, t.DisplayName, size)
}

// programIcon dibuja el icono de un programa de la lista o, si no tiene,
// el glifo genérico ic.
func (a *App) programIcon(gtx C, p *inventory.Program, ic iconName, size unit.Dp) D {
	if p != nil && a.icons != nil {
		k := "~" + p.Entry.Key
		a.icons.know(config.Target{ID: k, DisplayName: p.DisplayName, Uninstall: []config.UninstallEntry{p.Entry}})
		if e := a.icons.get(k, a.invalidate); e != nil {
			return drawAppIconPlain(gtx, e, size)
		}
	}
	px := gtx.Dp(size)
	return layout.Center.Layout(withSize(gtx, px), iconW(ic, 16, colMuted))
}

func withSize(gtx C, px int) C {
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return gtx
}

// drawAppIconPlain dibuja solo el icono, sin el fondo.
func drawAppIconPlain(gtx C, e *appIcon, size unit.Dp) D {
	px := gtx.Dp(size)
	sc := float32(px) / float32(max(e.size.X, e.size.Y))
	st := op.Affine(f32.AffineId().Scale(f32.Pt(0, 0), f32.Pt(sc, sc))).Push(gtx.Ops)
	cl := clip.Rect{Max: e.size}.Push(gtx.Ops)
	e.op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	cl.Pop()
	st.Pop()
	return D{Size: image.Pt(px, px)}
}

// appIconByID es appIcon para un evento: solo se conoce el ID y el nombre.
func (a *App) appIconByID(gtx C, id, name string, size unit.Dp) D {
	if id == "" {
		return a.monogram(gtx, name, size)
	}
	return a.appIcon(gtx, config.Target{ID: id, DisplayName: name}, size)
}

func drawAppIcon(gtx C, e *appIcon, size unit.Dp) D {
	px := gtx.Dp(size)
	r := image.Rect(0, 0, px, px)
	// Fondo discreto, para que todas las filas tengan el mismo bloque.
	fillRect(gtx, colElevated, r, px*26/100)
	inner := px * 76 / 100
	off := (px - inner) / 2
	sc := float32(inner) / float32(max(e.size.X, e.size.Y))
	st := op.Affine(f32.AffineId().Scale(f32.Pt(0, 0), f32.Pt(sc, sc)).Offset(f32.Pt(float32(off), float32(off)))).Push(gtx.Ops)
	cl := clip.Rect{Max: e.size}.Push(gtx.Ops)
	e.op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	cl.Pop()
	st.Pop()
	return D{Size: r.Max}
}
