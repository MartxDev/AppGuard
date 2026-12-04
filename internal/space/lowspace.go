package space

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LowSpaceEvery es como mucho un aviso de poco espacio por disco y periodo.
const LowSpaceEvery = 24 * time.Hour

// LowSpaceState recuerda cuándo se avisó por última vez de cada disco.
type LowSpaceState map[string]time.Time

// LowSpaceDue devuelve los discos fijos con poco espacio de los que toca
// avisar ahora y apunta el aviso en st. Los extraíbles no se avisan: se
// llenan a propósito y van y vienen.
func LowSpaceDue(vols []Volume, st LowSpaceState, now time.Time) []Volume {
	var out []Volume
	for _, v := range vols {
		if v.Removable || v.Total <= 0 || !IsLow(v.Total, v.Free) {
			continue
		}
		k := strings.ToUpper(v.Root)
		if last, ok := st[k]; ok && now.Sub(last) < LowSpaceEvery && !last.After(now) {
			continue
		}
		st[k] = now
		out = append(out, v)
	}
	return out
}

// LoadLowSpace lee el estado (vacío si no existe o está dañado).
func LoadLowSpace(path string) LowSpaceState {
	st := LowSpaceState{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st == nil {
		st = LowSpaceState{}
	}
	return st
}

// SaveLowSpace guarda el estado (escritura atómica).
func SaveLowSpace(path string, st LowSpaceState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
