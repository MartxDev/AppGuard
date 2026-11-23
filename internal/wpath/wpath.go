// Package wpath contiene utilidades para rutas estilo Windows que funcionan en
// cualquier plataforma (para poder probarlas fuera de Windows). Todas las
// comparaciones son insensibles a mayúsculas, como en NTFS.
package wpath

import "strings"

// Norm normaliza una ruta de Windows: usa '\' como separador, elimina
// separadores duplicados y la barra final (salvo en la raíz de unidad "C:\").
func Norm(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	unc := strings.HasPrefix(p, `\\`)
	for strings.Contains(p, `\\`) {
		p = strings.ReplaceAll(p, `\\`, `\`)
	}
	if unc {
		p = `\` + p
	}
	if len(p) > 3 || (len(p) == 3 && p[1] != ':') {
		p = strings.TrimRight(p, `\`)
	}
	if len(p) == 2 && p[1] == ':' {
		p += `\`
	}
	return p
}

// Lower devuelve la ruta normalizada en minúsculas, útil como clave de mapa.
func Lower(p string) string { return strings.ToLower(Norm(p)) }

// Equal compara dos rutas sin distinguir mayúsculas.
func Equal(a, b string) bool { return strings.EqualFold(Norm(a), Norm(b)) }

// HasPrefix indica si path es dir o está dentro de dir.
func HasPrefix(path, dir string) bool {
	path, dir = Lower(path), Lower(dir)
	if path == "" || dir == "" {
		return false
	}
	if path == dir {
		return true
	}
	if !strings.HasSuffix(dir, `\`) {
		dir += `\`
	}
	return strings.HasPrefix(path, dir)
}

// IsStrictlyInside indica si path está dentro de dir y no es dir.
func IsStrictlyInside(path, dir string) bool {
	return HasPrefix(path, dir) && !Equal(path, dir)
}

// Base devuelve el último componente de la ruta.
func Base(p string) string {
	p = Norm(p)
	if i := strings.LastIndex(p, `\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Dir devuelve el directorio padre ("" si no tiene).
func Dir(p string) string {
	p = Norm(p)
	i := strings.LastIndex(p, `\`)
	if i < 0 {
		return ""
	}
	if i == 2 && p[1] == ':' { // "C:\algo" -> "C:\"
		if len(p) == 3 {
			return ""
		}
		return p[:3]
	}
	return p[:i]
}

// Join une componentes con '\'.
func Join(parts ...string) string {
	var out []string
	for _, s := range parts {
		if s != "" {
			out = append(out, strings.Trim(s, `\/`))
		}
	}
	if len(parts) > 0 && len(parts[0]) >= 2 && parts[0][1] == ':' && len(out) > 0 {
		out[0] = strings.TrimRight(parts[0], `\/`)
	}
	return Norm(strings.Join(out, `\`))
}

// Split separa una ruta en sus componentes (la unidad "C:" incluida).
func Split(p string) []string {
	p = Norm(p)
	if p == "" {
		return nil
	}
	var out []string
	for _, s := range strings.Split(p, `\`) {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Rel devuelve la ruta de path relativa a dir (sin barra inicial) y true si
// path está dentro de dir.
func Rel(path, dir string) (string, bool) {
	if !HasPrefix(path, dir) {
		return "", false
	}
	np, nd := Norm(path), Norm(dir)
	if len(np) == len(nd) {
		return "", true
	}
	return strings.TrimLeft(np[len(nd):], `\`), true
}

// IsAbs indica si la ruta es absoluta con letra de unidad ("C:\...").
func IsAbs(p string) bool {
	p = Norm(p)
	return len(p) >= 3 && p[1] == ':' && p[2] == '\\' &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
}

// Ext devuelve la extensión en minúsculas, con el punto (".exe").
func Ext(p string) string {
	b := Base(p)
	if i := strings.LastIndex(b, "."); i >= 0 {
		return strings.ToLower(b[i:])
	}
	return ""
}
