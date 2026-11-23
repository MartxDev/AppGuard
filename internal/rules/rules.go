// Package rules implementa la comparación de procesos con las reglas de
// los objetivos (comodines, rutas, empresa, producto y línea de comandos).
package rules

import (
	"strings"

	"appguard/internal/config"
	"appguard/internal/wpath"
)

// ProcView es la vista de un proceso que necesita el comparador. Las
// implementaciones deben cargar Company/Product/Cmdline de forma perezosa,
// porque solo se consultan si los campos baratos (nombre y ruta) ya encajan.
type ProcView interface {
	ExeName() string
	ExePath() string
	Company() string
	Product() string
	Cmdline() string
}

// Glob compara s con pattern sin distinguir mayúsculas. '*' representa
// cualquier secuencia (incluidos separadores de ruta) y '?' un carácter.
func Glob(pattern, s string) bool {
	p := []rune(strings.ToLower(pattern))
	t := []rune(strings.ToLower(s))
	pi, ti := 0, 0
	star, mark := -1, 0
	for ti < len(t) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]):
			pi++
			ti++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case star != -1:
			pi = star + 1
			mark++
			ti = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// HasWildcard indica si s contiene '*' o '?'.
func HasWildcard(s string) bool { return strings.ContainsAny(s, "*?") }

// Match indica si el proceso cumple todos los campos no vacíos de la regla.
// Una regla vacía nunca coincide.
func Match(r config.ProcessRule, p ProcView) bool {
	if r.IsEmpty() {
		return false
	}
	if r.Name != "" && !MatchName(r.Name, p.ExeName()) {
		return false
	}
	if r.Path != "" && !MatchPath(r.Path, p.ExePath()) {
		return false
	}
	if r.Company != "" && !MatchText(r.Company, p.Company()) {
		return false
	}
	if r.Product != "" && !MatchText(r.Product, p.Product()) {
		return false
	}
	if r.CmdlineContains != "" && !ContainsFold(p.Cmdline(), r.CmdlineContains) {
		return false
	}
	return true
}

// MatchAny indica si el proceso cumple alguna de las reglas.
func MatchAny(rs []config.ProcessRule, p ProcView) bool {
	for _, r := range rs {
		if Match(r, p) {
			return true
		}
	}
	return false
}

// MatchName compara el nombre del ejecutable. Sin comodines exige igualdad
// exacta; "foo" también coincide con "foo.exe".
func MatchName(pattern, name string) bool {
	if name == "" {
		return false
	}
	pattern = strings.TrimSpace(pattern)
	if HasWildcard(pattern) {
		return Glob(pattern, name)
	}
	if strings.EqualFold(pattern, name) {
		return true
	}
	return !strings.Contains(pattern, ".") && strings.EqualFold(pattern+".exe", name)
}

// MatchPath compara la ruta completa. Sin comodines, coincide si la ruta es
// igual al patrón o está dentro de esa carpeta.
func MatchPath(pattern, path string) bool {
	if path == "" {
		return false
	}
	pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "/", `\`)
	path = wpath.Norm(path)
	if HasWildcard(pattern) {
		return Glob(pattern, path)
	}
	return wpath.HasPrefix(path, pattern)
}

// MatchText compara textos de VersionInfo: con comodines usa Glob, sin ellos
// busca la subcadena (sin distinguir mayúsculas).
func MatchText(pattern, v string) bool {
	if v == "" {
		return false
	}
	pattern = strings.TrimSpace(pattern)
	if HasWildcard(pattern) {
		return Glob(pattern, v)
	}
	return ContainsFold(v, pattern)
}

// ContainsFold es strings.Contains sin distinguir mayúsculas.
func ContainsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// Static es una implementación simple de ProcView (útil en tests y demo).
type Static struct {
	Name, Path, Comp, Prod, Cmd string
}

func (s Static) ExeName() string { return s.Name }
func (s Static) ExePath() string { return s.Path }
func (s Static) Company() string { return s.Comp }
func (s Static) Product() string { return s.Prod }
func (s Static) Cmdline() string { return s.Cmd }
