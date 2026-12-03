// Package update mantiene AppGuard al día con las versiones publicadas en
// GitHub Releases: comprueba si hay una nueva, descarga el ejecutable de la
// arquitectura del equipo, verifica su SHA-256 (y, si se ha configurado una
// clave, la firma ed25519 de checksums.txt) y lo instala con
// "appguard setup --quiet --update". La lógica es Go puro para poder
// probarla en cualquier sistema; solo la instalación depende de Windows.
package update

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Repo es el repositorio de GitHub (dueño/nombre) del que salen las
// versiones. Se puede cambiar al compilar:
//
//	-ldflags "-X appguard/internal/update.Repo=dueño/AppGuard-releases"
var Repo = "MartxDev/AppGuard"

// PublicKey es la clave pública ed25519 (base64) con la que se firman las
// versiones. Si está vacía solo se verifica el SHA-256 de checksums.txt; si
// tiene valor, la firma checksums.txt.sig es obligatoria.
var PublicKey = ""

var (
	curMu   sync.RWMutex
	current = "dev"
)

// SetCurrent registra la versión del ejecutable (main.version).
func SetCurrent(v string) {
	curMu.Lock()
	current = strings.TrimSpace(v)
	curMu.Unlock()
}

// Current devuelve la versión del ejecutable.
func Current() string {
	curMu.RLock()
	defer curMu.RUnlock()
	return current
}

// Version es una versión semántica. Ahead > 0 indica una compilación
// posterior a la etiqueta (git describe: v1.2.3-4-gabcdef).
type Version struct {
	Major, Minor, Patch int
	Pre                 string // prelanzamiento: rc.1, beta…
	Ahead               int
	Dirty               bool
}

var (
	reSemver   = regexp.MustCompile(`^[vV]?(\d+)\.(\d+)\.(\d+)(?:-(.+))?$`)
	reDescribe = regexp.MustCompile(`^(\d+)-g[0-9a-fA-F]+(-dirty)?$`)
)

// ParseVersion interpreta "v1.2.3", "1.2.3-rc.1" o "v1.2.3-4-gabc-dirty".
func ParseVersion(s string) (Version, bool) {
	m := reSemver.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, false
	}
	var v Version
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	switch suf := m[4]; {
	case suf == "":
	case suf == "dirty":
		v.Dirty = true
	case reDescribe.MatchString(suf):
		d := reDescribe.FindStringSubmatch(suf)
		v.Ahead, _ = strconv.Atoi(d[1])
		v.Dirty = d[2] != ""
	default:
		v.Pre = strings.TrimSuffix(suf, "-dirty")
		v.Dirty = v.Pre != suf
	}
	return v, true
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Compare devuelve -1, 0 o 1. Un prelanzamiento va antes que la versión y
// una compilación posterior a la etiqueta (Ahead) va después.
func Compare(a, b Version) int {
	for _, d := range []int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d != 0 {
			return sign(d)
		}
	}
	switch {
	case a.Pre != "" && b.Pre == "":
		return -1
	case a.Pre == "" && b.Pre != "":
		return 1
	case a.Pre != b.Pre:
		return comparePre(a.Pre, b.Pre)
	}
	return sign(a.Ahead - b.Ahead)
}

func sign(d int) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}

// comparePre compara identificadores de prelanzamiento según semver.
func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				return sign(an - bn)
			}
		case aerr == nil:
			return -1 // los numéricos van antes
		case berr == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	return sign(len(as) - len(bs))
}

// IsDev indica una compilación de desarrollo: sin versión, con cambios sin
// confirmar o posterior a la última etiqueta. No se actualiza sola.
func IsDev(s string) bool {
	v, ok := ParseVersion(s)
	return !ok || v.Dirty || v.Ahead > 0
}

// Newer indica si latest es más nueva que cur. Una versión de desarrollo
// sin número se considera más antigua que cualquier versión publicada.
func Newer(latest, cur string) bool {
	l, ok := ParseVersion(latest)
	if !ok {
		return false
	}
	c, ok := ParseVersion(cur)
	if !ok {
		return true
	}
	return Compare(l, c) > 0
}

// Same indica si dos versiones son la misma (ignorando la "v").
func Same(a, b string) bool {
	va, ok1 := ParseVersion(a)
	vb, ok2 := ParseVersion(b)
	return ok1 && ok2 && Compare(va, vb) == 0
}
