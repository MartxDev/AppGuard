// Package history guarda y lee lo que AppGuard ha hecho y se puede revisar o
// deshacer después: los informes de cada aplicación (qué se borró y cuánto
// espacio se liberó) y las copias .reg de las claves borradas.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Report resume una aplicación hecha desde la interfaz o la línea de órdenes.
type Report struct {
	Time     time.Time `json:"time"`
	TargetID string    `json:"targetId"`
	Name     string    `json:"name"`
	Action   string    `json:"action"` // config.Action
	Killed   []string  `json:"killed,omitempty"`
	Removed  []string  `json:"removed,omitempty"`
	Pending  []string  `json:"pending,omitempty"`
	Errors   []string  `json:"errors,omitempty"`
	Remain   []string  `json:"remaining,omitempty"`
	// Freed son los bytes liberados en las carpetas de la app (medidos antes
	// y después); 0 si no se midió.
	Freed int64 `json:"freed,omitempty"`
	// BackupDir es la carpeta con las copias .reg de esta aplicación.
	BackupDir string `json:"backupDir,omitempty"`
}

// Clean indica que no quedaron restos ni errores.
func (r Report) Clean() bool { return len(r.Remain) == 0 && len(r.Errors) == 0 }

const timeLayout = "20060102-150405"

// SaveReport escribe el informe en dir como <fecha>_<id>.json y borra los
// más antiguos si hay más de keep.
func SaveReport(dir string, r Report, keep int) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s_%s.json", r.Time.Format(timeLayout), safeName(r.TargetID))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", err
	}
	if keep > 0 {
		prune(dir, ".json", keep)
	}
	return path, nil
}

// LoadReports devuelve los n informes más recientes (del más nuevo al más
// antiguo). Los dañados se ignoran.
func LoadReports(dir string, n int) ([]Report, error) {
	names, err := sortedNames(dir, func(e os.DirEntry) bool {
		return !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".json")
	})
	if err != nil {
		return nil, err
	}
	var out []Report
	for _, name := range names {
		if n > 0 && len(out) >= n {
			break
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var r Report
		if json.Unmarshal(b, &r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// Backup es una carpeta de copias .reg (una por aplicación que borró claves).
type Backup struct {
	Dir      string
	Time     time.Time
	TargetID string
	Name     string   // nombre de la app, si se conoce
	Files    []string // rutas de los .reg
}

// ParseBackupDir interpreta el nombre de una carpeta de copias
// (<fecha>_<id>, como la crea el pipeline).
func ParseBackupDir(name string) (time.Time, string, bool) {
	ts, id, ok := strings.Cut(name, "_")
	if !ok || id == "" {
		return time.Time{}, "", false
	}
	t, err := time.ParseInLocation(timeLayout, ts, time.Local)
	if err != nil {
		return time.Time{}, "", false
	}
	return t, id, true
}

// ListBackups devuelve las copias de dir, de la más reciente a la más
// antigua. names da el nombre de cada app por su id (puede ser nil).
func ListBackups(dir string, names func(id string) string) ([]Backup, error) {
	ds, err := sortedNames(dir, func(e os.DirEntry) bool { return e.IsDir() })
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, d := range ds {
		t, id, ok := ParseBackupDir(d)
		if !ok {
			continue
		}
		b := Backup{Dir: filepath.Join(dir, d), Time: t, TargetID: id}
		es, _ := os.ReadDir(b.Dir)
		for _, e := range es {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".reg") {
				b.Files = append(b.Files, filepath.Join(b.Dir, e.Name()))
			}
		}
		if len(b.Files) == 0 {
			continue
		}
		if names != nil {
			b.Name = names(id)
		}
		if b.Name == "" {
			b.Name = id
		}
		out = append(out, b)
	}
	return out, nil
}

// KeyName deduce la clave de registro de un archivo .reg de copia (su
// primera línea [HKEY_...]); si no puede, devuelve el nombre del archivo.
func KeyName(file string) string {
	b, err := os.ReadFile(file)
	if err == nil {
		s := decodeReg(b)
		for _, l := range strings.Split(s, "\n") {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
				return strings.Trim(l, "[]")
			}
		}
	}
	return strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
}

// decodeReg convierte el contenido de un .reg (UTF-16 LE con BOM, como lo
// exporta reg.exe, o texto) a string.
func decodeReg(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		b = b[2:]
		u := make([]rune, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, rune(uint16(b[i])|uint16(b[i+1])<<8))
		}
		return string(u)
	}
	return string(b)
}

// ErrNoFiles indica que la copia no tiene ningún .reg.
var ErrNoFiles = errors.New("la copia no contiene archivos .reg")

// sortedNames lista las entradas de dir que cumplen keep, de la más nueva a
// la más antigua (el nombre empieza por la fecha).
func sortedNames(dir string, keep func(os.DirEntry) bool) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range es {
		if keep(e) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

func prune(dir, ext string, keep int) {
	names, _ := sortedNames(dir, func(e os.DirEntry) bool {
		return !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ext)
	})
	for i := keep; i < len(names); i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	if s == "" {
		return "app"
	}
	return s
}
