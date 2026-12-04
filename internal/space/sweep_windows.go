//go:build windows

package space

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// sweepRule dice qué archivos de una carpeta cuentan (o se borran).
type sweepRule struct {
	MinAge    time.Duration
	Pattern   string // "" = todos
	Recursive bool
	Skip      map[string]bool // nombres (en minúsculas) que nunca se tocan
	// RemoveDirs: borrar las subcarpetas que queden vacías (nunca la raíz).
	RemoveDirs bool
	// RemoveLinks: los enlaces y uniones se quitan (solo el enlace: lo que
	// hay al otro lado no se toca ni se recorre).
	RemoveLinks bool
	// Seen cuenta cada archivo visto (para el progreso).
	Seen *atomic.Int64
}

// sweepResult es lo encontrado (o borrado) en una carpeta.
type sweepResult struct {
	Bytes  int64
	Files  int
	InUse  int
	Latest time.Time
	Errs   []string
}

func (r *sweepResult) err(path string, err error) {
	if len(r.Errs) < 20 {
		r.Errs = append(r.Errs, path+": "+err.Error())
	}
}

// sweep recorre una carpeta sin seguir enlaces ni uniones y, para cada
// archivo que cumple la regla, llama a act (nil = solo medir). Devuelve si
// la carpeta ha quedado vacía.
func sweep(ctx context.Context, dir string, rule sweepRule, cluster int64, now time.Time, act func(string) error, res *sweepResult) bool {
	if ctx.Err() != nil {
		return false
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && act != nil {
			res.err(dir, err)
		}
		return false
	}
	left := 0
	for _, e := range ents {
		if ctx.Err() != nil {
			return false
		}
		name := e.Name()
		p := join(dir, name)
		if rule.Skip[strings.ToLower(name)] {
			left++
			continue
		}
		fi, err := e.Info()
		if err != nil {
			left++
			continue
		}
		attrs, ctime, _, mtime := attrsOf(fi)
		if attrs&0x400 != 0 { // FILE_ATTRIBUTE_REPARSE_POINT: nunca se sigue
			if act != nil && rule.RemoveLinks && removeLink(p) == nil {
				continue
			}
			left++
			continue
		}
		age := mtime
		if ctime.After(age) {
			age = ctime
		}
		old := rule.MinAge <= 0 || now.Sub(age) >= rule.MinAge
		if fi.IsDir() {
			if !rule.Recursive {
				left++
				continue
			}
			empty := sweep(ctx, p, rule, cluster, now, act, res)
			if empty && rule.RemoveDirs && act != nil && old {
				if os.Remove(p) == nil {
					continue
				}
			}
			left++
			continue
		}
		if rule.Seen != nil {
			rule.Seen.Add(1)
		}
		if rule.Pattern != "" && !MatchName(rule.Pattern, name) {
			left++
			continue
		}
		if !old {
			left++
			continue
		}
		size := allocated(p, fi.Size(), attrs, cluster)
		if act != nil {
			if err := act(p); err != nil {
				left++
				if errors.Is(err, errInUse) {
					res.InUse++
				} else if !errors.Is(err, fs.ErrNotExist) {
					res.err(p, err)
				}
				continue
			}
		}
		res.Bytes += size
		res.Files++
		if age.After(res.Latest) {
			res.Latest = age
		}
	}
	return left == 0
}

// join une carpeta y nombre sin normalizar el nombre (un archivo con
// espacios al final sigue siendo ese archivo).
func join(dir, name string) string {
	if strings.HasSuffix(dir, `\`) {
		return dir + name
	}
	return dir + `\` + name
}

// treeInfo mide una carpeta entera: tamaño en disco, archivos y la fecha
// más reciente (creación o modificación) de cualquier archivo.
func treeInfo(ctx context.Context, dir string, cluster int64) sweepResult {
	var r sweepResult
	sweep(ctx, dir, sweepRule{Recursive: true}, cluster, time.Now(), nil, &r)
	return r
}
