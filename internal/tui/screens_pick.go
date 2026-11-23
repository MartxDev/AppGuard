package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"appguard/internal/config"
	"appguard/internal/inventory"
)

// ---------------------------------------------------------------------------
// Programas instalados + Store

type programPicker struct {
	id        int
	c         *ctx
	list      pickList
	sp        spinner.Model
	progs     []inventory.Program
	appx      []inventory.Appx
	loading   int
	appxErr   string
	progsDone bool
}

type programsMsg struct {
	id    int
	progs []inventory.Program
	err   error
}
type appxMsg struct {
	id   int
	appx []inventory.Appx
	err  error
}

func (m programsMsg) to() int { return m.id }
func (m appxMsg) to() int     { return m.id }

func newProgramPicker(c *ctx) *programPicker {
	p := &programPicker{id: c.newID(), c: c, sp: spinner.New(spinner.WithSpinner(spinner.Dot))}
	p.list = newPickList(c, false, true, "No hay programas que coincidan.")
	return p
}

func (p *programPicker) ID() int       { return p.id }
func (p *programPicker) Title() string { return "Programas instalados" }
func (p *programPicker) Help() string {
	return "escribe para buscar · ↑/↓ moverse · Enter elegir · Esc volver"
}
func (p *programPicker) Init() tea.Cmd {
	p.loading = 2
	id, b := p.id, p.c.b
	return tea.Batch(p.sp.Tick,
		func() tea.Msg { ps, err := b.InstalledPrograms(); return programsMsg{id, ps, err} },
		func() tea.Msg { as, err := b.AppxPackages(); return appxMsg{id, as, err} })
}

func (p *programPicker) rebuild() {
	var items []*pickItem
	for i := range p.progs {
		pr := p.progs[i]
		it := &pickItem{Title: pr.DisplayName, Right: strings.TrimSpace(pr.Publisher + "  " + pr.Version), Value: pr}
		if pr.Hidden {
			it.Tag = "oculto"
		}
		it.Detail = []string{
			"Ámbito: " + pr.Scope + "   Ubicación: " + orDash(pr.InstallLocation),
			"Desinstalador: " + orDash(pr.Entry.UninstallString),
			"Clave: " + pr.Entry.Key,
		}
		items = append(items, it)
	}
	for i := range p.appx {
		a := p.appx[i]
		it := &pickItem{Title: a.Name, Right: a.Version, Tag: "Store", Value: a}
		prov := ""
		if a.Provisioned {
			prov = " (aprovisionado para nuevos usuarios)"
		}
		it.Detail = []string{"Paquete: " + a.PackageFullName + prov, "Ubicación: " + orDash(a.InstallLocation), "Editor: " + a.Publisher}
		items = append(items, it)
	}
	p.list.SetItems(items)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func (p *programPicker) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case programsMsg:
		p.loading--
		p.progsDone = true
		p.progs = v.progs
		if v.err != nil {
			p.appxErr = v.err.Error()
		}
		p.rebuild()
	case appxMsg:
		p.loading--
		p.appx = v.appx
		if v.err != nil {
			p.appxErr = "Store: " + v.err.Error()
		}
		p.rebuild()
	case spinner.TickMsg:
		if p.loading > 0 {
			var cmd tea.Cmd
			p.sp, cmd = p.sp.Update(msg)
			return p, cmd
		}
	case tea.KeyMsg:
		switch v.String() {
		case "esc":
			return p, pop()
		case "enter":
			it := p.list.Current()
			if it == nil {
				return p, nil
			}
			b, c := p.c.b, p.c
			switch val := it.Value.(type) {
			case inventory.Program:
				return p, push(newLoading(c, "Analizando", "Analizando "+val.DisplayName+" (carpetas, servicios, tareas, registro)…", func() (screen, error) {
					prop, err := b.FromProgram(val)
					if err != nil {
						return nil, err
					}
					return newReview(c, prop, false), nil
				}))
			case inventory.Appx:
				return p, push(newLoading(c, "Analizando", "Analizando el paquete "+val.Name+"…", func() (screen, error) {
					prop, err := b.FromAppx(val)
					if err != nil {
						return nil, err
					}
					return newReview(c, prop, false), nil
				}))
			}
		}
		_, cmd := p.list.Update(msg)
		return p, cmd
	}
	return p, nil
}

func (p *programPicker) View() string {
	var b strings.Builder
	status := fmt.Sprintf("%d programas", len(p.progs))
	if len(p.appx) > 0 {
		status += fmt.Sprintf(" + %d paquetes de la Store", len(p.appx))
	}
	if p.loading > 0 {
		status += "  " + p.sp.View() + " cargando"
		if p.progsDone {
			status += " paquetes de la Store…"
		}
	}
	if p.appxErr != "" {
		status += "  " + p.c.st.warn.Render(p.appxErr)
	}
	b.WriteString(p.c.st.dim.Render(status) + "\n")
	b.WriteString(p.list.View())
	return b.String()
}

// ---------------------------------------------------------------------------
// Procesos en ejecución (selección múltiple)

type processPicker struct {
	id      int
	c       *ctx
	list    pickList
	sp      spinner.Model
	loading bool
	err     string
	count   int
}

type procsMsg struct {
	id     int
	groups []inventory.ProcGroup
	err    error
}

func (m procsMsg) to() int { return m.id }

func newProcessPicker(c *ctx) *processPicker {
	p := &processPicker{id: c.newID(), c: c, sp: spinner.New(spinner.WithSpinner(spinner.Dot))}
	p.list = newPickList(c, true, true, "No hay procesos que coincidan.")
	return p
}

func (p *processPicker) ID() int       { return p.id }
func (p *processPicker) Title() string { return "Procesos en ejecución" }
func (p *processPicker) Help() string {
	return "escribe para buscar · Espacio marcar · Enter continuar · F5 actualizar · Esc volver"
}
func (p *processPicker) load() tea.Cmd {
	p.loading = true
	id, b := p.id, p.c.b
	return tea.Batch(p.sp.Tick, func() tea.Msg { gs, err := b.ProcessGroups(); return procsMsg{id, gs, err} })
}
func (p *processPicker) Init() tea.Cmd { return p.load() }

func (p *processPicker) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case procsMsg:
		p.loading = false
		if v.err != nil {
			p.err = v.err.Error()
		}
		prev := map[string]bool{}
		for _, it := range p.list.items {
			if it.Selected {
				prev[it.Value.(inventory.ProcGroup).Key()] = true
			}
		}
		var items []*pickItem
		p.count = 0
		for _, g := range v.groups {
			p.count += g.Count()
			title := g.Name
			if g.Count() > 1 {
				title = fmt.Sprintf("%s  ×%d", g.Name, g.Count())
			}
			it := &pickItem{Title: title, Right: strings.TrimSpace(g.Company + "  " + g.Path), Value: g, Selected: prev[g.Key()]}
			it.Detail = []string{
				"Ruta: " + orDash(g.Path),
				"Empresa: " + orDash(g.Company) + "   Producto: " + orDash(g.Product) + "   Descripción: " + orDash(g.Desc),
				"Línea de comandos: " + orDash(g.Cmdline),
				fmt.Sprintf("PID: %v", g.PIDs),
			}
			items = append(items, it)
		}
		p.list.SetItems(items)
	case spinner.TickMsg:
		if p.loading {
			var cmd tea.Cmd
			p.sp, cmd = p.sp.Update(msg)
			return p, cmd
		}
	case tea.KeyMsg:
		switch v.String() {
		case "esc":
			return p, pop()
		case "f5", "ctrl+r":
			return p, p.load()
		case "enter":
			sel := p.list.Selected()
			if len(sel) == 0 {
				return p, nil
			}
			var gs []inventory.ProcGroup
			for _, it := range sel {
				gs = append(gs, it.Value.(inventory.ProcGroup))
			}
			b, c := p.c.b, p.c
			return p, push(newLoading(c, "Analizando", fmt.Sprintf("Analizando %d ejecutable(s): carpeta, programa, servicios, tareas…", len(gs)), func() (screen, error) {
				prop, err := b.FromProcesses(gs)
				if err != nil {
					return nil, err
				}
				return newReview(c, prop, false), nil
			}))
		}
		_, cmd := p.list.Update(msg)
		return p, cmd
	}
	return p, nil
}

func (p *processPicker) View() string {
	st := p.c.st
	head := fmt.Sprintf("%d procesos en %d ejecutables. Marca con Espacio todos los de la app (p. ej. sus varias tareas).", p.count, len(p.list.items))
	if p.loading {
		head = p.sp.View() + " leyendo procesos…"
	}
	if p.err != "" {
		head += "  " + st.err.Render(p.err)
	}
	return st.dim.Render(head) + "\n" + p.list.View()
}

// ---------------------------------------------------------------------------
// Patrón con vista previa en vivo

type ruleForm struct {
	id       int
	c        *ctx
	inputs   []textinput.Model
	focus    int
	seq      int
	preview  []inventory.ProcGroup
	valErr   string
	checking bool
}

type previewTick struct{ id, seq int }
type previewMsg struct {
	id, seq int
	groups  []inventory.ProcGroup
	err     error
}

func (m previewTick) to() int { return m.id }
func (m previewMsg) to() int  { return m.id }

var ruleLabels = []string{
	"Nombre del exe   ",
	"Ruta o carpeta   ",
	"Empresa          ",
	"Producto         ",
	"Línea de comandos",
	"Nombre del objetivo",
}

var rulePlaceholders = []string{
	"foo*.exe  ·  *updater*  ·  fooapp.exe",
	`*\FooApp\*  ·  C:\Program Files\FooApp`,
	"texto de la empresa del exe (Foo Corp)",
	"texto del producto del exe",
	"texto que debe aparecer en la línea de comandos",
	"cómo se llamará en AppGuard (opcional)",
}

func newRuleForm(c *ctx) *ruleForm {
	f := &ruleForm{id: c.newID(), c: c}
	for i := range ruleLabels {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = rulePlaceholders[i]
		ti.CharLimit = 260
		ti.Width = 60
		f.inputs = append(f.inputs, ti)
	}
	f.inputs[0].Focus()
	return f
}

func (f *ruleForm) rule() config.ProcessRule {
	v := func(i int) string { return strings.TrimSpace(f.inputs[i].Value()) }
	return config.ProcessRule{Name: v(0), Path: v(1), Company: v(2), Product: v(3), CmdlineContains: v(4)}
}

func (f *ruleForm) ID() int       { return f.id }
func (f *ruleForm) Title() string { return "Patrón" }
func (f *ruleForm) Help() string {
	return "Tab/↑/↓ cambiar campo · Enter continuar · Esc volver · * = cualquier texto, ? = un carácter"
}
func (f *ruleForm) Init() tea.Cmd { return textinput.Blink }

func (f *ruleForm) schedule() tea.Cmd {
	f.seq++
	id, seq := f.id, f.seq
	return tea.Tick(350*time.Millisecond, func(time.Time) tea.Msg { return previewTick{id, seq} })
}

func (f *ruleForm) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case previewTick:
		if v.seq != f.seq {
			return f, nil
		}
		r := f.rule()
		if r.IsEmpty() {
			f.preview, f.valErr = nil, ""
			return f, nil
		}
		if err := f.c.b.ValidateRule(r); err != nil {
			f.preview, f.valErr = nil, err.Error()
			return f, nil
		}
		f.valErr, f.checking = "", true
		id, seq, b := f.id, f.seq, f.c.b
		return f, func() tea.Msg { gs, err := b.PreviewRule(r); return previewMsg{id, seq, gs, err} }
	case previewMsg:
		if v.seq != f.seq {
			return f, nil
		}
		f.checking = false
		f.preview = v.groups
		if v.err != nil {
			f.valErr = v.err.Error()
		}
	case tea.KeyMsg:
		switch v.String() {
		case "esc":
			return f, pop()
		case "tab", "down":
			f.setFocus(f.focus + 1)
			return f, nil
		case "shift+tab", "up":
			f.setFocus(f.focus - 1)
			return f, nil
		case "enter":
			r := f.rule()
			if r.IsEmpty() {
				f.valErr = "rellena al menos un campo"
				return f, nil
			}
			if err := f.c.b.ValidateRule(r); err != nil {
				f.valErr = err.Error()
				return f, nil
			}
			name := strings.TrimSpace(f.inputs[5].Value())
			b, c := f.c.b, f.c
			return f, push(newLoading(c, "Analizando", "Analizando los procesos que coinciden…", func() (screen, error) {
				prop, err := b.FromRule(r, name)
				if err != nil {
					return nil, err
				}
				return newReview(c, prop, false), nil
			}))
		}
		var cmd tea.Cmd
		before := f.inputs[f.focus].Value()
		f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
		if f.inputs[f.focus].Value() != before && f.focus < 5 {
			return f, tea.Batch(cmd, f.schedule())
		}
		return f, cmd
	}
	return f, nil
}

func (f *ruleForm) setFocus(i int) {
	n := len(f.inputs)
	f.inputs[f.focus].Blur()
	f.focus = (i + n) % n
	f.inputs[f.focus].Focus()
}

func (f *ruleForm) View() string {
	st := f.c.st
	var b strings.Builder
	b.WriteString("Un proceso coincide si cumple TODOS los campos que rellenes.\n\n")
	for i, in := range f.inputs {
		label := ruleLabels[i]
		if i == f.focus {
			label = st.sel.Render("› " + label)
		} else {
			label = "  " + label
		}
		if i == 5 {
			b.WriteString("\n")
		}
		b.WriteString(label + "  " + in.View() + "\n")
	}
	b.WriteString("\n")
	switch {
	case f.valErr != "":
		b.WriteString(st.err.Render("✗ " + f.valErr))
	case f.rule().IsEmpty():
		b.WriteString(st.dim.Render("Escribe un patrón para ver qué procesos coinciden ahora mismo."))
	case f.checking:
		b.WriteString(st.dim.Render("comprobando…"))
	default:
		total := 0
		for _, g := range f.preview {
			total += g.Count()
		}
		if total == 0 {
			b.WriteString(st.warn.Render("Ahora mismo no coincide ningún proceso (se vigilará igualmente)."))
		} else {
			b.WriteString(st.ok.Render(fmt.Sprintf("✓ Coincide ahora con %d procesos:", total)) + "\n")
			max := f.c.bodyHeight() - 14
			if max < 3 {
				max = 3
			}
			for i, g := range f.preview {
				if i >= max {
					b.WriteString(st.dim.Render(fmt.Sprintf("  … y %d ejecutables más", len(f.preview)-max)))
					break
				}
				b.WriteString(fmt.Sprintf("  %s ×%d  %s\n", g.Name, g.Count(), st.dim.Render(truncate(g.Path, f.c.bodyWidth()-30))))
			}
		}
	}
	return b.String()
}
