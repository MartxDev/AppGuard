package space

import (
	"sort"

	"appguard/internal/wpath"
)

// Selection es lo que el usuario ha marcado.
type Selection struct {
	// Cats son las categorías marcadas (las que no van elemento a elemento).
	Cats map[string]bool
	// Items son las decisiones en las categorías que van elemento a
	// elemento (id del elemento → acción). Sin entrada = mantener.
	Items map[string]Action
	// Recycle: lo personal va a la Papelera (por defecto) en vez de
	// borrarse definitivamente.
	Recycle bool
	// Dest es el disco al que se mueve ("D:\").
	Dest string
}

// NewSelection marca lo que viene marcado por defecto.
func NewSelection(r *Report) Selection {
	s := Selection{Cats: map[string]bool{}, Items: map[string]Action{}, Recycle: true}
	for _, c := range r.Categories {
		if c.DefaultOn && !c.PerItem && c.Blocked == "" && len(c.Items) > 0 {
			s.Cats[c.ID] = true
		}
	}
	if len(r.Targets) > 0 {
		s.Dest = r.Targets[0].Root
	}
	return s
}

// Estimate es lo que se espera que pase con el disco.
type Estimate struct {
	// Now es lo que baja el disco al terminar.
	Now int64
	// Bin es lo que va a la Papelera: no se libera hasta vaciarla.
	Bin int64
	// NoRoom y NoRoomBytes son los archivos y carpetas personales que no
	// caben en la Papelera (con lo que ya tiene y lo que se le envía antes):
	// se saltan, nunca se borran definitivamente sin elegir «Definitivo».
	NoRoom      int
	NoRoomBytes int64
	// InDocker es lo que se borra dentro de Docker y no se notará en el
	// disco sin compactar su disco virtual.
	InDocker int64
	// Moved es lo que sale de este disco hacia otro (ya incluido en Now).
	Moved int64
	// Unknown cuenta las categorías cuyo tamaño solo se sabe al terminar.
	Unknown int
	// Count es el número de elementos marcados.
	Count int
	// Uninstall son los programas que se desinstalan aparte.
	Uninstall int
}

// Any indica que hay algo que hacer.
func (e Estimate) Any() bool { return e.Count > 0 }

// selectable indica si la categoría se puede marcar.
func selectable(c *Category) bool { return c.Blocked == "" && len(c.Items) > 0 }

// pick es un elemento marcado con la acción elegida.
type pick struct {
	cat *Category
	it  Item
	act Action
}

// picks devuelve lo marcado, sin solapes: lo que está dentro de una carpeta
// marcada sigue lo que se decida para la carpeta (no se cuenta ni se toca
// dos veces), y un duplicado no se borra si la copia que se conserva se va
// a borrar o mover.
func (r *Report) picks(s Selection) []pick {
	var out []pick
	for i := range r.Categories {
		c := &r.Categories[i]
		if !selectable(c) {
			continue
		}
		for _, it := range c.Items {
			a := ActDelete
			if c.PerItem {
				x, ok := s.Items[it.ID]
				if !ok || x == ActKeep || !allowed(it, x) {
					continue
				}
				a = x
			} else if !s.Cats[c.ID] {
				continue
			}
			out = append(out, pick{c, it, a})
		}
	}
	// Carpetas y archivos concretos: primero las rutas más cortas.
	type held struct {
		path string
		dir  bool
		gone bool // se borra o se mueve
	}
	var hold []held
	covered := func(p string) bool {
		for _, h := range hold {
			if wpath.Equal(p, h.path) || (h.dir && wpath.HasPrefix(p, h.path)) {
				return true
			}
		}
		return false
	}
	pathOf := func(p pick) string {
		if (p.it.Op.Kind == OpFile || p.it.Op.Kind == OpDir) && p.act != ActUninstall {
			return p.it.Op.Path
		}
		return ""
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		return len(wpath.Split(pathOf(out[idx[a]]))) < len(wpath.Split(pathOf(out[idx[b]])))
	})
	drop := make([]bool, len(out))
	for _, i := range idx {
		p := pathOf(out[i])
		if p == "" {
			continue
		}
		if covered(p) {
			drop[i] = true
			continue
		}
		hold = append(hold, held{path: p, dir: out[i].it.Op.Kind == OpDir, gone: out[i].act == ActDelete || out[i].act == ActMove})
	}
	gone := func(p string) bool {
		for _, h := range hold {
			if h.gone && (wpath.Equal(p, h.path) || (h.dir && wpath.HasPrefix(p, h.path))) {
				return true
			}
		}
		return false
	}
	var res []pick
	for i, p := range out {
		if drop[i] {
			continue
		}
		if k := p.it.Op.Keep; k != "" && gone(k) {
			continue
		}
		res = append(res, p)
	}
	return res
}

// Estimate calcula lo que liberaría la selección. Lo borrado dentro de
// Docker solo cuenta si se compacta su disco (o si es disperso); lo que va a
// la Papelera se enseña aparte.
func (r *Report) Estimate(s Selection) Estimate {
	var e Estimate
	compact := false
	if c := r.Category(CatDockerCmp); c != nil && selectable(c) && s.Cats[c.ID] {
		compact = true
	}
	// Lo que aún cabe en la Papelera: el 90 % de su capacidad menos lo que
	// ya tiene (salvo que se vacíe antes, que es lo primero que se hace).
	binRoom := r.BinCapacity / 10 * 9
	if c := r.Category(CatRecycle); c != nil && !(selectable(c) && s.Cats[c.ID]) {
		binRoom -= c.Bytes()
	}
	seen := map[string]bool{}
	for _, p := range r.picks(s) {
		c, it, a := p.cat, p.it, p.act
		if c.PerItem {
			e.Count++
		} else if !seen[c.ID] {
			seen[c.ID] = true
			e.Count++
			if c.Precision == Unknown {
				e.Unknown++
			}
		}
		b := itemBytes(it, a)
		switch {
		case a == ActUninstall:
			e.Uninstall++
		case c.InDocker && !compact && !r.DockerSparse:
			e.InDocker += b
		case a == ActDelete && it.Personal && s.Recycle:
			if it.TooBigForBin || b > binRoom {
				e.NoRoom++
				e.NoRoomBytes += b
			} else {
				binRoom -= b
				e.Bin += b
			}
		case a == ActMove:
			e.Now += b
			e.Moved += b
		default:
			e.Now += b
		}
	}
	return e
}

// itemBytes es lo que libera un elemento con esa acción.
func itemBytes(it Item, a Action) int64 {
	switch a {
	case ActKeep, ActUninstall:
		return 0
	case ActCompress:
		r := it.Ratio
		if r <= 0 {
			r = 0
		}
		if r > 0.95 {
			r = 0.95
		}
		return int64(float64(it.Bytes) * r)
	}
	return it.Bytes
}

// stepOrder ordena el plan: primero lo rápido y seguro, Docker antes de
// compactar su disco, lo personal después y lo lento (DISM) al final.
func stepOrder(p PlanItem) int {
	op := p.Item.Op
	switch {
	case op.Kind == OpRecycleBin:
		return 0
	case op.Kind == OpContents || op.Kind == OpFiles:
		return 1
	case op.Kind == OpCommand && op.Command == CmdDeliveryOpt:
		return 2
	case op.Kind == OpCommand && isDockerCommand(op.Command) && op.Command != CmdDockerCompact:
		if op.Command == CmdDockerContainers {
			// Los contenedores, después de las imágenes: así las imágenes
			// que usaban no quedan libres y no se borran sin estar en la
			// lista.
			return 4
		}
		return 3
	case op.Kind == OpCommand && op.Command == CmdDockerCompact:
		return 5
	case op.Kind == OpDir && op.Regen:
		return 6
	case op.Kind == OpDir && !p.Item.Personal:
		return 7 // Windows.old
	case p.Action == ActMove:
		return 8
	case p.Action == ActCompress:
		return 9
	case p.Item.Personal:
		return 10
	case op.Kind == OpCommand && (op.Command == CmdRestorePoints || op.Command == CmdHibernateOff):
		return 11
	case op.Kind == OpCommand && op.Command == CmdComponentCleanup:
		return 12
	}
	return 13
}

// BuildPlan convierte la selección en la lista ordenada de lo que se hará.
// Los elementos «Desinstalar» no entran: se hacen con Desinstalar limpio.
func (r *Report) BuildPlan(s Selection) Plan {
	p := Plan{Volume: r.Volume, Estimate: r.Estimate(s)}
	for _, x := range r.picks(s) {
		if x.act == ActUninstall {
			continue
		}
		pi := PlanItem{Category: x.cat.ID, Title: x.cat.Title, Item: x.it, Action: x.act}
		// Lo personal va a la Papelera; si no cabe, se salta al limpiar
		// (nunca se borra definitivamente sin haber elegido «Definitivo»).
		if x.act == ActDelete && x.it.Personal && s.Recycle {
			pi.Recycle = true
		}
		if x.act == ActMove {
			if s.Dest == "" {
				continue
			}
			pi.Dest = s.Dest
		}
		p.Items = append(p.Items, pi)
	}
	sort.SliceStable(p.Items, func(i, j int) bool { return stepOrder(p.Items[i]) < stepOrder(p.Items[j]) })
	return p
}

// allowed indica si la acción es una de las que admite el elemento.
func allowed(it Item, a Action) bool {
	if a == ActKeep {
		return true
	}
	for _, x := range it.Actions {
		if x == a {
			return true
		}
	}
	return false
}

// Steps agrupa el plan en pasos con nombre, en orden.
func (p Plan) Steps() []string {
	var out []string
	seen := map[string]bool{}
	for _, it := range p.Items {
		n := StepName(it)
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
