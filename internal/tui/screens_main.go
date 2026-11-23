package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

// ---------------------------------------------------------------------------
// Menú principal

type menuScreen struct {
	id      int
	c       *ctx
	ol      optionList
	status  string
	targets int
	msg     string
}

type menuInfoMsg struct {
	id      int
	status  string
	targets int
}

func (m menuInfoMsg) to() int { return m.id }

func newMenu(c *ctx) *menuScreen {
	m := &menuScreen{id: c.newID(), c: c, status: "…"}
	m.ol = optionList{c: c}
	m.build()
	return m
}

func (m *menuScreen) ID() int       { return m.id }
func (m *menuScreen) Title() string { return "Inicio" }
func (m *menuScreen) Help() string  { return "↑/↓ moverse · Enter elegir · 1-5 atajo · q salir" }

func (m *menuScreen) build() {
	m.ol.set([]option{
		{Label: "Añadir una app a bloquear", Desc: "Elígela de los programas instalados, de los procesos en ejecución o con un patrón de nombre.",
			Do: func() tea.Cmd { return push(newSource(m.c)) }},
		{Label: fmt.Sprintf("Apps vigiladas (%d)", m.targets), Desc: "Ver estado, aplicar ahora, editar, pausar o desbloquear.",
			Do: func() tea.Cmd { return push(newTargets(m.c)) }},
		{Label: "Servicio en segundo plano: " + m.status, Desc: "Instalar, iniciar, detener o desinstalar el vigilante.",
			Do: func() tea.Cmd { return push(newService(m.c)) }},
		{Label: "Ver registro de actividad", Desc: "Qué se ha detectado, finalizado, borrado y bloqueado.",
			Do: func() tea.Cmd { return push(newLogScreen(m.c)) }},
		{Label: "Salir", Do: quit},
	})
}

func (m *menuScreen) refresh() tea.Cmd {
	id, b := m.id, m.c.b
	return func() tea.Msg {
		n := 0
		if cfg, err := b.LoadConfig(); err == nil {
			n = len(cfg.Targets)
		}
		return menuInfoMsg{id: id, status: b.ServiceStatus(), targets: n}
	}
}

func (m *menuScreen) Init() tea.Cmd { return m.refresh() }

func (m *menuScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case focusMsg:
		return m, m.refresh()
	case menuInfoMsg:
		m.status, m.targets = v.status, v.targets
		m.build()
	case tea.KeyMsg:
		if v.String() == "q" || v.String() == "esc" {
			return m, quit()
		}
		if _, cmd := m.ol.Update(msg); cmd != nil {
			return m, cmd
		}
	}
	return m, nil
}

func (m *menuScreen) View() string {
	st := m.c.st
	var b strings.Builder
	b.WriteString("Detecta una app intrusiva, finaliza sus procesos aunque se relancen,\n")
	b.WriteString("la desinstala a fondo y bloquea que se vuelva a instalar.\n\n")
	b.WriteString(m.ol.View())
	if m.status == "no instalado" && m.targets > 0 {
		b.WriteString("\n" + st.warn.Render("⚠ Hay apps configuradas pero el servicio no está instalado: no se vigilan en segundo plano."))
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Elegir cómo añadir

type sourceScreen struct {
	id int
	c  *ctx
	ol optionList
}

func newSource(c *ctx) *sourceScreen {
	s := &sourceScreen{id: c.newID(), c: c, ol: optionList{c: c}}
	s.ol.set([]option{
		{Label: "Desde programas instalados", Desc: "Lista de \"Aplicaciones instaladas\" (incluidas las ocultas) y paquetes de la Microsoft Store.",
			Do: func() tea.Cmd { return push(newProgramPicker(c)) }},
		{Label: "Desde procesos en ejecución (Administrador de tareas)", Desc: "Para cuando la app ya no sale en programas instalados pero sigue abriendo procesos. Puedes marcar varios.",
			Do: func() tea.Cmd { return push(newProcessPicker(c)) }},
		{Label: "Por patrón (nombre, carpeta, empresa…)", Desc: "Para procesos con nombres que cambian: p. ej. foo*.exe o *\\FooApp\\*. Verás en vivo qué coincide.",
			Do: func() tea.Cmd { return push(newRuleForm(c)) }},
	})
	return s
}

func (s *sourceScreen) ID() int       { return s.id }
func (s *sourceScreen) Title() string { return "Añadir" }
func (s *sourceScreen) Help() string  { return "↑/↓ moverse · Enter elegir · Esc volver" }
func (s *sourceScreen) Init() tea.Cmd { return nil }
func (s *sourceScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "esc" {
		return s, pop()
	}
	_, cmd := s.ol.Update(msg)
	return s, cmd
}
func (s *sourceScreen) View() string {
	return "¿Cómo quieres identificar la app?\n\n" + s.ol.View()
}

// ---------------------------------------------------------------------------
// Pantalla de espera genérica: ejecuta work y la sustituye por el resultado.

type loadingScreen struct {
	id    int
	c     *ctx
	title string
	text  string
	sp    spinner.Model
	work  func() tea.Msg
	err   string
}

type loadedMsg struct {
	id   int
	next screen
	err  error
}

func (m loadedMsg) to() int { return m.id }

func newLoading(c *ctx, title, text string, work func() (screen, error)) *loadingScreen {
	l := &loadingScreen{id: c.newID(), c: c, title: title, text: text, sp: spinner.New(spinner.WithSpinner(spinner.Dot))}
	id := l.id
	l.work = func() tea.Msg {
		next, err := work()
		return loadedMsg{id: id, next: next, err: err}
	}
	return l
}

func (l *loadingScreen) ID() int       { return l.id }
func (l *loadingScreen) Title() string { return l.title }
func (l *loadingScreen) Help() string  { return "Esc volver" }
func (l *loadingScreen) Init() tea.Cmd { return tea.Batch(l.sp.Tick, l.work) }
func (l *loadingScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case loadedMsg:
		if v.err != nil {
			l.err = v.err.Error()
			return l, nil
		}
		return l, replace(v.next)
	case spinner.TickMsg:
		var cmd tea.Cmd
		l.sp, cmd = l.sp.Update(msg)
		return l, cmd
	case tea.KeyMsg:
		if v.String() == "esc" || (l.err != "" && v.String() == "enter") {
			return l, pop()
		}
	}
	return l, nil
}
func (l *loadingScreen) View() string {
	if l.err != "" {
		return l.c.st.err.Render("Error: "+l.err) + "\n\nPulsa Enter para volver."
	}
	return l.sp.View() + " " + l.text
}

// ---------------------------------------------------------------------------
// Servicio

type serviceScreen struct {
	id     int
	c      *ctx
	ol     optionList
	status string
	busy   bool
	out    string
	sp     spinner.Model
	ask    string // acción pendiente de confirmar
}

type serviceMsg struct {
	id     int
	status string
	out    string
	err    error
}

func (m serviceMsg) to() int { return m.id }

func newService(c *ctx) *serviceScreen {
	s := &serviceScreen{id: c.newID(), c: c, ol: optionList{c: c}, status: "…", sp: spinner.New(spinner.WithSpinner(spinner.Dot))}
	s.build()
	return s
}

func (s *serviceScreen) build() {
	installed := s.status != "no instalado"
	running := s.status == "en ejecución"
	s.ol.set([]option{
		{Label: "Instalar / actualizar e iniciar", Desc: "Copia AppGuard a Program Files y lo registra como servicio (inicio automático, se reinicia si falla).",
			Do: func() tea.Cmd { return s.run("install") }},
		{Label: "Iniciar", Disabled: !installed || running, Do: func() tea.Cmd { return s.run("start") }},
		{Label: "Detener", Disabled: !running, Desc: "Deja de vigilar hasta que lo vuelvas a iniciar (o se reinicie el equipo).",
			Do: func() tea.Cmd { return s.run("stop") }},
		{Label: "Desinstalar el servicio", Disabled: !installed, Desc: "Mantiene la configuración y los bloqueos (IFEO y carpetas).",
			Do: func() tea.Cmd { s.ask = "uninstall"; return nil }},
		{Label: "Desinstalar todo", Desc: "Quita todos los bloqueos, borra la configuración, los registros y el servicio.",
			Do: func() tea.Cmd { s.ask = "purge"; return nil }},
		{Label: "Volver", Do: pop},
	})
}

func (s *serviceScreen) run(action string) tea.Cmd {
	s.busy, s.out, s.ask = true, "", ""
	id, b := s.id, s.c.b
	return tea.Batch(s.sp.Tick, func() tea.Msg {
		out, err := b.ServiceAction(action)
		return serviceMsg{id: id, status: b.ServiceStatus(), out: out, err: err}
	})
}

func (s *serviceScreen) ID() int       { return s.id }
func (s *serviceScreen) Title() string { return "Servicio" }
func (s *serviceScreen) Help() string  { return "↑/↓ moverse · Enter elegir · Esc volver" }
func (s *serviceScreen) Init() tea.Cmd {
	id, b := s.id, s.c.b
	return func() tea.Msg { return serviceMsg{id: id, status: b.ServiceStatus()} }
}
func (s *serviceScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case serviceMsg:
		s.busy = false
		s.status = v.status
		if v.out != "" || v.err != nil {
			s.out = strings.TrimSpace(v.out)
			if v.err != nil {
				s.out = strings.TrimSpace(s.out + "\n" + s.c.st.err.Render("Error: "+v.err.Error()))
			}
		}
		s.build()
	case spinner.TickMsg:
		if s.busy {
			var cmd tea.Cmd
			s.sp, cmd = s.sp.Update(msg)
			return s, cmd
		}
	case tea.KeyMsg:
		if s.busy {
			return s, nil
		}
		if s.ask != "" {
			switch v.String() {
			case "s", "S", "y", "Y":
				return s, s.run(s.ask)
			default:
				s.ask = ""
			}
			return s, nil
		}
		if v.String() == "esc" {
			return s, pop()
		}
		_, cmd := s.ol.Update(msg)
		return s, cmd
	}
	return s, nil
}
func (s *serviceScreen) View() string {
	st := s.c.st
	var b strings.Builder
	col := st.ok
	if s.status != "en ejecución" {
		col = st.warn
	}
	b.WriteString("Estado: " + col.Render(s.status) + "\n\n")
	b.WriteString(s.ol.View())
	if s.busy {
		b.WriteString("\n" + s.sp.View() + " trabajando…")
	}
	if s.ask != "" {
		q := "¿Desinstalar el servicio? (s/N)"
		if s.ask == "purge" {
			q = "¿Quitar TODOS los bloqueos y borrar la configuración y el servicio? (s/N)"
		}
		b.WriteString("\n" + st.warn.Render(q))
	}
	if s.out != "" {
		b.WriteString("\n\n" + s.out)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Registro

type logScreen struct {
	id      int
	c       *ctx
	vp      viewport.Model
	blocked bool
	ready   bool
}

type logMsg struct {
	id    int
	lines []string
	err   error
}

func (m logMsg) to() int { return m.id }

func newLogScreen(c *ctx) *logScreen {
	return &logScreen{id: c.newID(), c: c}
}

func (l *logScreen) ID() int       { return l.id }
func (l *logScreen) Title() string { return "Registro" }
func (l *logScreen) Help() string {
	return "↑/↓/RePág/AvPág desplazar · Tab cambiar registro · r recargar · Esc volver"
}
func (l *logScreen) load() tea.Cmd {
	id, b, blocked := l.id, l.c.b, l.blocked
	return func() tea.Msg {
		var lines []string
		var err error
		if blocked {
			lines, err = b.BlockedTail(500)
		} else {
			lines, err = b.LogTail(500)
		}
		return logMsg{id: id, lines: lines, err: err}
	}
}
func (l *logScreen) Init() tea.Cmd {
	l.vp = viewport.New(l.c.bodyWidth(), l.c.bodyHeight()-2)
	return l.load()
}
func (l *logScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		l.vp.Width, l.vp.Height = l.c.bodyWidth(), l.c.bodyHeight()-2
	case logMsg:
		st := l.c.st
		var out []string
		if v.err != nil {
			out = append(out, st.dim.Render("(todavía no hay registro: "+v.err.Error()+")"))
		}
		for _, line := range v.lines {
			switch {
			case strings.Contains(line, "[ERROR]"):
				line = st.err.Render(line)
			case strings.Contains(line, "[AVISO]"):
				line = st.warn.Render(line)
			case strings.Contains(line, "✓"):
				line = st.ok.Render(line)
			}
			out = append(out, line)
		}
		if len(out) == 0 {
			out = append(out, st.dim.Render("(vacío)"))
		}
		l.vp.SetContent(strings.Join(out, "\n"))
		l.vp.GotoBottom()
		l.ready = true
	case tea.KeyMsg:
		switch v.String() {
		case "esc", "q":
			return l, pop()
		case "tab":
			l.blocked = !l.blocked
			return l, l.load()
		case "r":
			return l, l.load()
		}
		var cmd tea.Cmd
		l.vp, cmd = l.vp.Update(msg)
		return l, cmd
	}
	return l, nil
}
func (l *logScreen) View() string {
	name := "Actividad (appguard.log)"
	if l.blocked {
		name = "Ejecuciones bloqueadas (blocked.log)"
	}
	if !l.ready {
		return name + "\n\ncargando…"
	}
	return l.c.st.head.Render(name) + "  " + l.c.st.dim.Render(time.Now().Format("15:04:05")) + "\n" + l.vp.View()
}
