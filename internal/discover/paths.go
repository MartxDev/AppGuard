// Package discover construye objetivos (Target) a partir de un programa
// instalado, de procesos en ejecución o de un patrón. Este archivo contiene la
// lógica pura de rutas, independiente de Windows.
package discover

import (
	"strings"

	"appguard/internal/rules"
	"appguard/internal/wpath"
)

// Containers devuelve las carpetas "contenedoras" donde se instalan apps:
// la carpeta de la app es el primer nivel por debajo de ellas.
func Containers(systemDrive, programFiles, programFilesX86, programData string, profiles []string) []string {
	c := []string{systemDrive, programFiles, programFilesX86, programData}
	for _, p := range profiles {
		c = append(c, p,
			wpath.Join(p, `AppData\Local`), wpath.Join(p, `AppData\Roaming`),
			wpath.Join(p, `AppData\LocalLow`), wpath.Join(p, `AppData\Local\Programs`),
			wpath.Join(p, `AppData\Local\Temp`), wpath.Join(p, `Desktop`),
			wpath.Join(p, `Downloads`), wpath.Join(p, `Documents`))
	}
	var out []string
	for _, x := range c {
		if x != "" {
			out = append(out, wpath.Norm(x))
		}
	}
	return out
}

// InferInstallDir deduce la carpeta de instalación de un ejecutable: el primer
// nivel bajo el contenedor más profundo que lo contiene. Si ese primer nivel
// es la carpeta de la empresa (C:\Program Files\FooCorp\FooApp\foo.exe) y no
// la del producto, se usa el segundo nivel. Devuelve "" si el exe está suelto
// directamente en el contenedor.
func InferInstallDir(exe, company, product string, containers []string) string {
	exe = wpath.Norm(exe)
	best := ""
	for _, c := range containers {
		if wpath.IsStrictlyInside(exe, c) && len(c) > len(best) {
			best = c
		}
	}
	if best == "" {
		return wpath.Dir(exe)
	}
	rel, _ := wpath.Rel(exe, best)
	parts := wpath.Split(rel)
	if len(parts) < 2 {
		return ""
	}
	dir := wpath.Join(best, parts[0])
	if len(parts) >= 3 && company != "" && looksLikeVendor(parts[0], company) &&
		!similar(parts[0], product) && !genericSubdir(parts[1]) {
		dir = wpath.Join(dir, parts[1])
	}
	return dir
}

func squash(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

func similar(a, b string) bool {
	a, b = squash(a), squash(b)
	if a == "" || b == "" {
		return false
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

func looksLikeVendor(folder, company string) bool {
	f := squash(folder)
	c := squash(company)
	if len(f) < 3 || c == "" {
		return false
	}
	first := squash(strings.Fields(company)[0])
	return strings.Contains(c, f) || (len(first) >= 3 && strings.Contains(f, first))
}

func genericSubdir(s string) bool {
	l := strings.ToLower(s)
	switch l {
	case "bin", "lib", "x64", "x86", "app", "current", "resources", "program", "client", "common":
		return true
	}
	if l != "" && (l[0] >= '0' && l[0] <= '9') {
		return true
	}
	return strings.HasPrefix(l, "app-") || (len(l) > 1 && l[0] == 'v' && l[1] >= '0' && l[1] <= '9')
}

// profileVars mapea subcarpetas del perfil a variables de entorno.
var profileVars = []struct{ sub, v string }{
	{`AppData\Local`, "%LOCALAPPDATA%"},
	{`AppData\Roaming`, "%APPDATA%"},
	{"", "%USERPROFILE%"},
}

// GeneralizeProfilePath convierte C:\Users\ana\AppData\Local\Foo en
// %LOCALAPPDATA%\Foo para que el objetivo se aplique a todos los usuarios.
func GeneralizeProfilePath(p string, profiles []string) string {
	n := wpath.Norm(p)
	for _, prof := range profiles {
		if !wpath.HasPrefix(n, prof) {
			continue
		}
		for _, pv := range profileVars {
			base := prof
			if pv.sub != "" {
				base = wpath.Join(prof, pv.sub)
			}
			if rel, ok := wpath.Rel(n, base); ok {
				if rel == "" {
					return pv.v
				}
				return pv.v + `\` + rel
			}
		}
	}
	return n
}

// ExpandProfilePath expande %LOCALAPPDATA%, %APPDATA% y %USERPROFILE% para
// cada perfil. Si la ruta no los usa, se devuelve tal cual.
func ExpandProfilePath(p string, profiles []string) []string {
	up := strings.ToUpper(p)
	var v, sub string
	for _, pv := range profileVars {
		if strings.HasPrefix(up, pv.v) {
			v, sub = pv.v, pv.sub
			break
		}
	}
	if v == "" {
		return []string{wpath.Norm(p)}
	}
	rest := strings.TrimLeft(p[len(v):], `\/`)
	var out []string
	for _, prof := range profiles {
		base := prof
		if sub != "" {
			base = wpath.Join(prof, sub)
		}
		out = append(out, wpath.Join(base, rest))
	}
	return out
}

// RulePatternForDir crea un patrón de ruta para una carpeta. Si está dentro
// de un perfil, se sustituye el usuario por '*' (C:\Users\*\AppData\...\*).
func RulePatternForDir(dir string, usersDir string, profiles []string) string {
	n := wpath.Norm(dir)
	for _, prof := range profiles {
		if rel, ok := wpath.Rel(n, prof); ok && rel != "" {
			return wpath.Join(usersDir, "*", rel) + `\*`
		}
	}
	if strings.HasPrefix(n, "%") {
		for _, pv := range profileVars {
			if strings.HasPrefix(strings.ToUpper(n), pv.v) {
				rest := strings.TrimLeft(n[len(pv.v):], `\`)
				return wpath.Join(usersDir, "*", pv.sub, rest) + `\*`
			}
		}
	}
	return n + `\*`
}

// CommonName devuelve un nombre "limpio" para buscar carpetas homónimas: se
// quitan versiones y sufijos como "(x64)".
func CommonName(displayName string) string {
	s := displayName
	if i := strings.IndexAny(s, "(["); i > 0 {
		s = s[:i]
	}
	fields := strings.Fields(s)
	for len(fields) > 1 {
		last := fields[len(fields)-1]
		if strings.ContainsAny(last[:1], "0123456789vV") && strings.ContainsAny(last, "0123456789") {
			fields = fields[:len(fields)-1]
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(fields, " "))
}

// MatchesDisplayName compara el DisplayName de una entrada Uninstall con el
// patrón del objetivo (comodines o igualdad sin mayúsculas).
func MatchesDisplayName(pattern, displayName string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || displayName == "" {
		return false
	}
	if rules.HasWildcard(pattern) {
		return rules.Glob(pattern, displayName)
	}
	return strings.EqualFold(pattern, strings.TrimSpace(displayName))
}
