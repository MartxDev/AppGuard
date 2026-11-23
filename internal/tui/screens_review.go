package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"appguard/internal/config"
	"appguard/internal/logx"
)

// ---------------------------------------------------------------------------
// Revisión: qué se ha detectado, con casillas

type rowKind int

const (
	rowName rowKind = iota
	rowAction
	rowToggle
	rowHeader
	rowItem
)

type reviewRow struct {
	kind    rowKind
	label   string
	section string
	idx     int
	toggle  string
}

type section struct {
	key, title, note string
	labels           []string
	removeOnly       bool
}

type reviewScreen struct {
	id       int
	c        *ctx
	base     config.Target
	warnings []string
	editing  bool
	checked  map[string][]bool
	rows     []reviewRow
	cursor   int
	offset   int
	naming   bool
	name     textinput.Model
}

func newReview(c *ctx, p Proposal, editing bool) *reviewScreen {
	r := &reviewScreen{id: c.newID(), c: c, base: p.Target, warnings: p.Warnings, editing: editing, checked: map[string][]bool{}}
	r.name = textinput.New()
	r.name.Prompt = ""
	r.name.CharLimit = 80
	r.name.Width = 60
	r.name.SetValue(p.Target.DisplayName)
	for _, s := range r.sections() {
		v := make([]bool, len(s.labels))
		for i := range v {
			v[i] = true
		}
		r.checked[s.key] = v
	}
	r.buildRows()
	r.cursor = 1
	return r
}

func (r *reviewScreen) sections() []section {
	t := r.base
	var ss []section
	add := func(key, title, note string, removeOnly bool, labels []string) {
		if len(labels) > 0 {
			ss = append(ss, section{key: key, title: title, note: note, labels: labels, removeOnly: removeOnly})
		}
	}
	var l []string
	for _, x := range t.ProcessRules {
		l = append(l, x.String())
	}
	add("rules", "Reglas de procesos (se finalizan al aparecer)", "", false, l)
	l = nil
	for _, x := range t.IFEONames {
		l = append(l, x)
	}
	add("ifeo", "Ejecutables que se bloquean por nombre (IFEO)", "", false, l)
	l = nil
	for _, x := range t.Services {
		l = append(l, x)
	}
	add("services", "Servicios", "", false, l)
	l = nil
	for _, x := range t.ScheduledTasks {
		l = append(l, x)
	}
	add("tasks", "Tareas programadas", "", false, l)
	l = nil
	for _, x := range t.RunEntries {
		l = append(l, x.Name+" → "+x.Value)
	}
	add("runs", "Inicio automático (Run)", "", false, l)
	l = nil
	for _, x := range t.Uninstall {
		l = append(l, x.DisplayName+"  ("+x.Key+")")
	}
	add("uninstall", "Programa instalado (se usa su desinstalador)", "", true, l)
	add("dirs", "Carpetas de instalación (se borran y se bloquean)", "", true, t.InstallDirs)
	add("extra", "Otras carpetas de datos (se borran)", "", true, t.ExtraPaths)
	add("keys", "Claves de registro (se borran con copia .reg)", "", true, t.RegistryKeys)
	l = nil
	for _, x := range t.Appx {
		l = append(l, x.Name)
	}
	add("appx", "Paquetes de la Microsoft Store", "", true, l)
	return ss
}

func (r *reviewScreen) buildRows() {
	t := r.base
	rows := []reviewRow{{kind: rowName}, {kind: rowAction}}
	if t.Action == config.ActionKill {
		rows = append(rows, reviewRow{kind: rowToggle, toggle: "cut", label: "Cortar también lo que la relanza (servicios, tareas, inicio automático)"})
	}
	rows = append(rows, reviewRow{kind: rowToggle, toggle: "ifeo", label: "Impedir que se ejecute por nombre (IFEO)"})
	if t.Action == config.ActionRemove {
		rows = append(rows, reviewRow{kind: rowToggle, toggle: "tomb", label: "Bloquear la carpeta tras borrarla (impide reinstalar)"})
	}
	for _, s := range r.sections() {
		title := s.title
		if s.removeOnly && t.Action == config.ActionKill {
			title += "  (solo con \"desinstalar a fondo\")"
		}
		rows = append(rows, reviewRow{kind: rowHeader, label: title, section: s.key})
		for i, lb := range s.labels {
			rows = append(rows, reviewRow{kind: rowItem, label: lb, section: s.key, idx: i})
		}
	}
	r.rows = rows
	if r.cursor >= len(rows) {
		r.cursor = len(rows) - 1
	}
}

func (r *reviewScreen) toggleValue(k string) bool {
	switch k {
	case "cut":
		return r.base.CutPersistence
	case "ifeo":
		return r.base.BlockIFEO
	case "tomb":
		return r.base.Tombstone
	}
	return false
}

func keep[T any](in []T, mask []bool) []T {
	var out []T
	for i, v := range in {
		if i < len(mask) && mask[i] {
			out = append(out, v)
		}
	}
	return out
}

// target construye el objetivo con lo marcado.
func (r *reviewScreen) target() config.Target {
	t := r.base
	t.DisplayName = strings.TrimSpace(r.name.Value())
	if t.DisplayName == "" {
		t.DisplayName = r.base.DisplayName
	}
	t.ProcessRules = keep(t.ProcessRules, r.checked["rules"])
	t.IFEONames = keep(t.IFEONames, r.checked["ifeo"])
	t.Services = keep(t.Services, r.checked["services"])
	t.ScheduledTasks = keep(t.ScheduledTasks, r.checked["tasks"])
	t.RunEntries = keep(t.RunEntries, r.checked["runs"])
	t.Uninstall = keep(t.Uninstall, r.checked["uninstall"])
	t.InstallDirs = keep(t.InstallDirs, r.checked["dirs"])
	t.ExtraPaths = keep(t.ExtraPaths, r.checked["extra"])
	t.RegistryKeys = keep(t.RegistryKeys, r.checked["keys"])
	t.Appx = keep(t.Appx, r.checked["appx"])
	return t
}

func (r *reviewScreen) ID() int       { return r.id }
func (r *reviewScreen) Title() string { return "Revisar" }
func (r *reviewScreen) Help() string {
	if r.naming {
		return "Enter aceptar nombre · Esc cancelar"
	}
	return "↑/↓ moverse · Espacio marcar/cambiar · n renombrar · Enter continuar · Esc volver"
}
func (r *reviewScreen) Init() tea.Cmd { return nil }

func (r *reviewScreen) move(d int) {
	i := r.cursor
	for {
		i += d
		if i < 0 || i >= len(r.rows) {
			return // sin vuelta: se queda en el primero/último
		}
		if r.rows[i].kind != rowHeader {
			r.cursor = i
			return
		}
	}
}

func (r *reviewScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return r, nil
	}
	if r.naming {
		switch k.String() {
		case "enter", "esc":
			if k.String() == "esc" {
				r.name.SetValue(r.base.DisplayName)
			}
			r.naming = false
			r.name.Blur()
			return r, nil
		}
		var cmd tea.Cmd
		r.name, cmd = r.name.Update(msg)
		return r, cmd
	}
	switch k.String() {
	case "esc":
		return r, pop()
	case "up", "k":
		r.move(-1)
	case "down", "j":
		r.move(1)
	case "pgdown":
		for i := 0; i < 10; i++ {
			r.move(1)
		}
	case "pgup":
		for i := 0; i < 10; i++ {
			r.move(-1)
		}
	case "n":
		r.naming = true
		r.name.Focus()
		return r, textinput.Blink
	case " ", "left", "right":
		row := r.rows[r.cursor]
		switch row.kind {
		case rowName:
			r.naming = true
			r.name.Focus()
			return r, textinput.Blink
		case rowAction:
			if r.base.Action == config.ActionKill {
				r.base.Action = config.ActionRemove
				r.base.Tombstone = len(r.base.InstallDirs) > 0
			} else {
				r.base.Action = config.ActionKill
			}
			r.buildRows()
		case rowToggle:
			switch row.toggle {
			case "cut":
				r.base.CutPersistence = !r.base.CutPersistence
			case "ifeo":
				r.base.BlockIFEO = !r.base.BlockIFEO
			case "tomb":
				r.base.Tombstone = !r.base.Tombstone
			}
		case rowItem:
			m := r.checked[row.section]
			m[row.idx] = !m[row.idx]
		}
	case "enter":
		if r.rows[r.cursor].kind == rowName {
			r.naming = true
			r.name.Focus()
			return r, textinput.Blink
		}
		t := r.target()
		errs, warns := r.c.b.Validate(&t)
		return r, push(newConfirm(r.c, t, errs, warns, r.editing))
	}
	return r, nil
}

func (r *reviewScreen) View() string {
	st := r.c.st
	w := r.c.bodyWidth()
	var b strings.Builder
	head := 0
	for _, wn := range r.warnings {
		for _, l := range wrap("⚠ "+wn, w) {
			b.WriteString(st.warn.Render(l) + "\n")
			head++
		}
	}
	if head > 0 {
		b.WriteString("\n")
		head++
	}
	avail := r.c.bodyHeight() - head - 1
	if avail < 5 {
		avail = 5
	}
	if r.cursor < r.offset {
		r.offset = r.cursor
	}
	if r.cursor >= r.offset+avail {
		r.offset = r.cursor - avail + 1
	}
	// Si justo encima está la cabecera de la sección, se muestra también.
	if r.offset > 0 && r.offset == r.cursor && r.rows[r.offset-1].kind == rowHeader {
		r.offset--
	}
	end := r.offset + avail
	if end > len(r.rows) {
		end = len(r.rows)
	}
	for i := r.offset; i < end; i++ {
		row := r.rows[i]
		cur := "  "
		if i == r.cursor {
			cur = st.sel.Render("› ")
		}
		var line string
		switch row.kind {
		case rowName:
			v := r.name.Value()
			if r.naming {
				v = r.name.View()
			}
			line = cur + "Nombre: " + st.key.Render(v)
		case rowAction:
			kill, rem := "( )", "( )"
			if r.base.Action == config.ActionKill {
				kill = st.check.Render("(•)")
			} else {
				rem = st.check.Render("(•)")
			}
			line = cur + "Acción: " + kill + " Solo finalizar procesos   " + rem + " Finalizar + desinstalar a fondo + bloquear"
		case rowToggle:
			box := "[ ]"
			if r.toggleValue(row.toggle) {
				box = st.check.Render("[x]")
			}
			line = cur + box + " " + row.label
		case rowHeader:
			line = st.head.Render("▸ " + row.label)
		case rowItem:
			box := "[ ]"
			if r.checked[row.section][row.idx] {
				box = st.check.Render("[x]")
			}
			line = cur + "  " + box + " " + truncate(row.label, w-10)
		}
		b.WriteString(line + "\n")
	}
	if end < len(r.rows) {
		b.WriteString(st.dim.Render(fmt.Sprintf("  ↓ %d filas más", len(r.rows)-end)))
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Confirmación

type confirmScreen struct {
	id      int
	c       *ctx
	t       config.Target
	errs    []error
	warns   []string
	ol      optionList
	editing bool
	saved   string
}

type savedMsg struct {
	id  int
	err error
}

func (m savedMsg) to() int { return m.id }

func newConfirm(c *ctx, t config.Target, errs []error, warns []string, editing bool) *confirmScreen {
	s := &confirmScreen{id: c.newID(), c: c, t: t, errs: errs, warns: warns, editing: editing, ol: optionList{c: c}}
	if len(errs) > 0 {
		s.ol.set([]option{{Label: "Volver y corregir", Do: pop}})
		return s
	}
	s.ol.set([]option{
		{Label: "Aplicar ahora y vigilar", Desc: "Guarda el objetivo, lo aplica ya (verás cada paso) y el servicio lo vigila a partir de ahora.",
			Do: func() tea.Cmd { return push(newProgress(c, t, modeApply, true)) }},
		{Label: "Solo guardar y vigilar", Desc: "No toca nada ahora; el servicio actuará cuando detecte la app.",
			Do: func() tea.Cmd { return s.save() }},
		{Label: "Simulación (no cambia nada)", Desc: "Muestra exactamente lo que se haría.",
			Do: func() tea.Cmd { return push(newProgress(c, t, modeDry, false)) }},
		{Label: "Volver", Do: pop},
	})
	return s
}

func (s *confirmScreen) save() tea.Cmd {
	id, b, t := s.id, s.c.b, s.t
	return func() tea.Msg {
		cfg, err := b.LoadConfig()
		if err == nil {
			cfg.Upsert(t)
			err = b.SaveConfig(cfg)
		}
		if err == nil {
			_ = b.NotifyService()
		}
		return savedMsg{id, err}
	}
}

func (s *confirmScreen) ID() int       { return s.id }
func (s *confirmScreen) Title() string { return "Confirmar" }
func (s *confirmScreen) Help() string  { return "↑/↓ moverse · Enter elegir · Esc volver" }
func (s *confirmScreen) Init() tea.Cmd { return nil }
func (s *confirmScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case savedMsg:
		if v.err != nil {
			s.saved = s.c.st.err.Render("Error al guardar: " + v.err.Error())
			return s, nil
		}
		s.saved = s.c.st.ok.Render("✓ Guardado. Pulsa Enter para volver al inicio.")
		s.ol.set([]option{{Label: "Volver al inicio", Do: func() tea.Cmd { return toRoot(nil) }}})
	case tea.KeyMsg:
		if v.String() == "esc" {
			return s, pop()
		}
		_, cmd := s.ol.Update(msg)
		return s, cmd
	}
	return s, nil
}

func summary(c *ctx, t config.Target) string {
	st := c.st
	var b strings.Builder
	b.WriteString(st.key.Render(t.DisplayName) + "  " + st.dim.Render(t.Publisher) + "\n")
	b.WriteString("Acción: " + t.Action.Label() + "\n")
	parts := []string{fmt.Sprintf("%d reglas de procesos", len(t.ProcessRules))}
	if t.Action == config.ActionRemove {
		parts = append(parts,
			fmt.Sprintf("%d programas", len(t.Uninstall)),
			fmt.Sprintf("%d carpetas", len(t.InstallDirs)+len(t.ExtraPaths)),
			fmt.Sprintf("%d claves", len(t.RegistryKeys)))
	}
	if t.Action == config.ActionRemove || t.CutPersistence {
		parts = append(parts, fmt.Sprintf("%d servicios", len(t.Services)), fmt.Sprintf("%d tareas", len(t.ScheduledTasks)),
			fmt.Sprintf("%d inicios automáticos", len(t.RunEntries)))
	}
	if len(t.Appx) > 0 {
		parts = append(parts, fmt.Sprintf("%d paquetes de la Store", len(t.Appx)))
	}
	b.WriteString(strings.Join(parts, " · ") + "\n")
	var blocks []string
	if t.BlockIFEO && len(t.IFEONames) > 0 {
		blocks = append(blocks, fmt.Sprintf("IFEO para %d exe", len(t.IFEONames)))
	}
	if t.Action == config.ActionRemove && t.Tombstone {
		blocks = append(blocks, "carpeta bloqueada")
	}
	if len(blocks) > 0 {
		b.WriteString("Bloqueo: " + strings.Join(blocks, ", ") + "\n")
	}
	return b.String()
}

func (s *confirmScreen) View() string {
	st := s.c.st
	var b strings.Builder
	b.WriteString(summary(s.c, s.t) + "\n")
	for _, e := range s.errs {
		b.WriteString(st.err.Render("✗ "+e.Error()) + "\n")
	}
	for _, w := range s.warns {
		b.WriteString(st.warn.Render("⚠ "+w) + "\n")
	}
	if len(s.errs)+len(s.warns) > 0 {
		b.WriteString("\n")
	}
	b.WriteString(s.ol.View())
	if s.saved != "" {
		b.WriteString("\n" + s.saved)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Progreso en directo

type progressMode int

const (
	modeApply progressMode = iota
	modeDry
	modeUnblock
)

type progressScreen struct {
	id     int
	c      *ctx
	t      config.Target
	mode   progressMode
	save   bool
	lines  []string
	vp     viewport.Model
	sp     spinner.Model
	ch     chan tea.Msg
	done   bool
	res    ApplyResult
	errs   []string
	svc    string
	svcOut string
	busy   bool
}

type progLine struct {
	id int
	e  logx.Entry
}
type progDone struct {
	id   int
	res  ApplyResult
	errs []string
	svc  string
}
type progSvc struct {
	id  int
	out string
	err error
	svc string
}

func (m progLine) to() int { return m.id }
func (m progDone) to() int { return m.id }
func (m progSvc) to() int  { return m.id }

func newProgress(c *ctx, t config.Target, mode progressMode, save bool) *progressScreen {
	return &progressScreen{id: c.newID(), c: c, t: t, mode: mode, save: save, sp: spinner.New(spinner.WithSpinner(spinner.Dot))}
}

func (p *progressScreen) ID() int { return p.id }
func (p *progressScreen) Title() string {
	switch p.mode {
	case modeDry:
		return "Simulación"
	case modeUnblock:
		return "Desbloquear"
	}
	return "Aplicando"
}
func (p *progressScreen) Help() string {
	if !p.done {
		return "trabajando… (↑/↓ desplazar)"
	}
	if p.svc == "no instalado" && p.mode == modeApply {
		return "i instalar el servicio ahora · Enter volver al inicio · ↑/↓ desplazar"
	}
	return "Enter volver al inicio · Esc volver · ↑/↓ desplazar"
}

func (p *progressScreen) wait() tea.Cmd {
	ch := p.ch
	return func() tea.Msg { return <-ch }
}

func (p *progressScreen) Init() tea.Cmd {
	p.vp = viewport.New(p.c.bodyWidth(), p.c.bodyHeight()-6)
	p.ch = make(chan tea.Msg, 512)
	id, b, t, mode, save, ch := p.id, p.c.b, p.t, p.mode, p.save, p.ch
	go func() {
		line := func(e logx.Entry) { ch <- progLine{id, e} }
		info := func(format string, a ...any) {
			line(logx.Entry{Level: logx.Info, Msg: fmt.Sprintf(format, a...)})
		}
		var res ApplyResult
		var errs []string
		switch mode {
		case modeApply:
			if save {
				cfg, err := b.LoadConfig()
				if err == nil {
					cfg.Upsert(t)
					err = b.SaveConfig(cfg)
				}
				if err != nil {
					errs = append(errs, "no se pudo guardar la configuración: "+err.Error())
				} else {
					info("✓ configuración guardada")
				}
			}
			res = b.Apply(t, false, line)
			if err := b.NotifyService(); err == nil {
				info("✓ el servicio vigilará este objetivo")
			}
		case modeDry:
			res = b.Apply(t, true, line)
		case modeUnblock:
			errs = b.Unblock(t, line)
			cfg, err := b.LoadConfig()
			if err == nil && cfg.Remove(t.ID) {
				err = b.SaveConfig(cfg)
			}
			if err != nil {
				errs = append(errs, err.Error())
			} else {
				info("✓ eliminado de la lista de apps vigiladas")
			}
			_ = b.NotifyService()
		}
		ch <- progDone{id: id, res: res, errs: errs, svc: b.ServiceStatus()}
	}()
	return tea.Batch(p.sp.Tick, p.wait())
}

func (p *progressScreen) render() {
	p.vp.SetContent(strings.Join(p.lines, "\n"))
	p.vp.GotoBottom()
}

func (p *progressScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	st := p.c.st
	switch v := msg.(type) {
	case progLine:
		l := v.e.Msg
		switch {
		case v.e.Level >= logx.Error || strings.Contains(l, "✗"):
			l = st.err.Render(l)
		case v.e.Level == logx.Warn:
			l = st.warn.Render(l)
		case strings.Contains(l, "✓"):
			l = st.ok.Render(l)
		case strings.Contains(l, "[SIMULACIÓN]"):
			l = st.check.Render(l)
		}
		for _, wl := range wrap(l, p.c.bodyWidth()) {
			p.lines = append(p.lines, wl)
		}
		p.render()
		return p, p.wait()
	case progDone:
		p.done, p.res, p.svc = true, v.res, v.svc
		p.errs = append(p.errs, v.errs...)
		return p, nil
	case progSvc:
		p.busy = false
		p.svc = v.svc
		p.svcOut = strings.TrimSpace(v.out)
		if v.err != nil {
			p.svcOut += "\n" + st.err.Render("Error: "+v.err.Error())
		}
	case spinner.TickMsg:
		if !p.done {
			var cmd tea.Cmd
			p.sp, cmd = p.sp.Update(msg)
			return p, cmd
		}
	case tea.KeyMsg:
		if p.done && !p.busy {
			switch v.String() {
			case "enter":
				return p, toRoot(nil)
			case "esc":
				return p, pop()
			case "i":
				if p.svc == "no instalado" && p.mode == modeApply {
					p.busy = true
					id, b := p.id, p.c.b
					return p, func() tea.Msg {
						out, err := b.ServiceAction("install")
						return progSvc{id: id, out: out, err: err, svc: b.ServiceStatus()}
					}
				}
			}
		}
		var cmd tea.Cmd
		p.vp, cmd = p.vp.Update(msg)
		return p, cmd
	}
	return p, nil
}

func (p *progressScreen) View() string {
	st := p.c.st
	var b strings.Builder
	b.WriteString(st.key.Render(p.t.DisplayName) + " — " + p.t.Action.Label() + "\n")
	b.WriteString(p.vp.View() + "\n")
	if !p.done {
		b.WriteString(p.sp.View() + " trabajando…")
		return b.String()
	}
	r := p.res
	switch p.mode {
	case modeDry:
		b.WriteString(st.ok.Render("Simulación terminada: no se ha cambiado nada."))
	case modeUnblock:
		if len(p.errs) == 0 {
			b.WriteString(st.ok.Render("✓ Desbloqueado y eliminado de la lista."))
		}
	default:
		sum := fmt.Sprintf("Procesos finalizados: %d · Elementos borrados: %d", len(r.Killed), len(r.Removed))
		if len(r.Pending) > 0 {
			sum += fmt.Sprintf(" · Pendientes de reinicio: %d", len(r.Pending))
		}
		if len(r.Remaining) == 0 && len(r.Errors) == 0 {
			b.WriteString(st.ok.Render("✓ " + sum))
		} else {
			b.WriteString(st.warn.Render(sum))
			if len(r.Remaining) > 0 {
				b.WriteString("\n" + st.warn.Render("Quedan: "+truncate(strings.Join(r.Remaining, "; "), p.c.bodyWidth()-8)))
			}
		}
		if len(r.Pending) > 0 {
			b.WriteString("\n" + st.warn.Render("Reinicia el equipo para terminar de borrar los archivos en uso."))
		}
	}
	for _, e := range p.errs {
		b.WriteString("\n" + st.err.Render("✗ "+e))
	}
	if p.mode == modeApply && p.svc == "no instalado" {
		b.WriteString("\n" + st.warn.Render("El servicio no está instalado: pulsa i para instalarlo y vigilar en segundo plano."))
	}
	if p.busy {
		b.WriteString("\ninstalando el servicio…")
	}
	if p.svcOut != "" {
		b.WriteString("\n" + p.svcOut)
	}
	return b.String()
}
