package inventory

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrSizeLimit: la carpeta es tan grande que se dejó de contar (el tamaño
// devuelto es un mínimo).
var ErrSizeLimit = errors.New("medición incompleta")

// DirSize suma el tamaño de los archivos bajo dir sin seguir enlaces ni
// uniones (no se cuentan dos veces ni se sale de la carpeta). Se detiene a
// los maxFiles archivos o al pasar el tiempo indicado, y devuelve lo contado
// con ErrSizeLimit. Las subcarpetas sin permiso se saltan.
func DirSize(dir string, maxFiles int, timeout time.Duration) (int64, error) {
	dir = strings.TrimSpace(strings.Trim(dir, `"`))
	if dir == "" {
		return 0, errors.New("sin carpeta de instalación")
	}
	st, err := os.Stat(dir)
	if err != nil {
		return 0, err
	}
	if !st.IsDir() {
		return st.Size(), nil
	}
	deadline := time.Now().Add(timeout)
	var total int64
	files := 0
	stop := errors.New("stop")
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != dir {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // carpetas, enlaces, uniones…
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		files++
		if files >= maxFiles || (files%512 == 0 && time.Now().After(deadline)) {
			return stop
		}
		return nil
	})
	if err == stop {
		return total, ErrSizeLimit
	}
	return total, err
}

// HumanSize escribe un tamaño en B, KB, MB o GB con coma decimal.
func HumanSize(b int64) string {
	const k = 1024
	switch {
	case b < k:
		return itoa(b) + " B"
	case b < k*k:
		return itoa((b+k/2)/k) + " KB"
	case b < 100*k*k:
		return decimal(float64(b)/(k*k)) + " MB"
	case b < k*k*k:
		return itoa((b+k*k/2)/(k*k)) + " MB"
	}
	return decimal(float64(b)/(k*k*k)) + " GB"
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// decimal escribe con un decimal ("1,5"), sin decimal si es ",0".
func decimal(f float64) string {
	t := int64(f*10 + 0.5)
	s := itoa(t / 10)
	if t%10 != 0 {
		s += "," + itoa(t%10)
	}
	return s
}
