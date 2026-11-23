package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// screen es una pantalla de la pila de navegación.
type screen interface {
	ID() int
	Title() string
	Help() string
	Init() tea.Cmd
	Update(tea.Msg) (screen, tea.Cmd)
	View() string
}

// ctx se comparte entre pantallas.
type ctx struct {
	b      Backend
	w, h   int
	st     styles
	nextID int
}

func (c *ctx) newID() int { c.nextID++; return c.nextID }

// bodyHeight es el alto disponible para el contenido de una pantalla.
func (c *ctx) bodyHeight() int {
	if c.h <= 6 {
		return 10
	}
	return c.h - 4
}

func (c *ctx) bodyWidth() int {
	if c.w <= 20 {
		return 80
	}
	return c.w - 2
}

// Mensajes de navegación.
type pushMsg struct{ s screen }
type popMsg struct {
	n    int
	then tea.Msg
}
type replaceMsg struct{ s screen }
type rootMsg struct{ then tea.Msg }

// focusMsg se envía a una pantalla cuando vuelve a quedar arriba.
type focusMsg struct{}

// routed son mensajes asíncronos dirigidos a una pantalla concreta.
type routed interface{ to() int }

func push(s screen) tea.Cmd    { return func() tea.Msg { return pushMsg{s} } }
func replace(s screen) tea.Cmd { return func() tea.Msg { return replaceMsg{s} } }
func pop() tea.Cmd             { return func() tea.Msg { return popMsg{n: 1} } }
func popN(n int, then tea.Msg) tea.Cmd {
	return func() tea.Msg { return popMsg{n: n, then: then} }
}
func toRoot(then tea.Msg) tea.Cmd { return func() tea.Msg { return rootMsg{then} } }

// App es el modelo raíz.
type App struct {
	c     *ctx
	stack []screen
}

// Run arranca la interfaz.
func Run(b Backend) error {
	c := &ctx{b: b, st: newStyles(), w: 100, h: 30}
	app := &App{c: c, stack: []screen{newMenu(c)}}
	_, err := tea.NewProgram(app, tea.WithAltScreen()).Run()
	return err
}

func (a *App) top() screen { return a.stack[len(a.stack)-1] }

func (a *App) Init() tea.Cmd { return a.top().Init() }

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.c.w, a.c.h = m.Width, m.Height
	case tea.KeyMsg:
		if m.String() == "ctrl+c" {
			return a, tea.Quit
		}
	case pushMsg:
		a.stack = append(a.stack, m.s)
		return a, m.s.Init()
	case replaceMsg:
		a.stack[len(a.stack)-1] = m.s
		return a, m.s.Init()
	case popMsg:
		n := m.n
		if n < 1 {
			n = 1
		}
		if len(a.stack)-n < 1 {
			n = len(a.stack) - 1
		}
		if n == 0 && len(a.stack) == 1 {
			return a, tea.Quit
		}
		a.stack = a.stack[:len(a.stack)-n]
		cmds := []tea.Cmd{a.forward(focusMsg{})}
		if m.then != nil {
			cmds = append(cmds, a.forward(m.then))
		}
		return a, tea.Batch(cmds...)
	case rootMsg:
		a.stack = a.stack[:1]
		cmds := []tea.Cmd{a.forward(focusMsg{})}
		if m.then != nil {
			cmds = append(cmds, a.forward(m.then))
		}
		return a, tea.Batch(cmds...)
	case quitMsg:
		return a, tea.Quit
	case routed:
		for i, s := range a.stack {
			if s.ID() == m.to() {
				ns, cmd := s.Update(msg)
				a.stack[i] = ns
				return a, cmd
			}
		}
		return a, nil
	}
	return a, a.forward(msg)
}

func (a *App) forward(msg tea.Msg) tea.Cmd {
	s, cmd := a.top().Update(msg)
	a.stack[len(a.stack)-1] = s
	return cmd
}

type quitMsg struct{}

func quit() tea.Cmd { return func() tea.Msg { return quitMsg{} } }

func (a *App) View() string {
	st := a.c.st
	var crumbs []string
	for _, s := range a.stack {
		crumbs = append(crumbs, s.Title())
	}
	head := st.title.Render(" AppGuard ") + " " + st.crumb.Render(strings.Join(crumbs, " › "))
	if a.c.b.IsDemo() {
		head += " " + st.warn.Render("[DEMO: no se cambia nada]")
	}
	body := a.top().View()
	help := st.help.Render(truncate(a.top().Help()+" · ctrl+c salir", a.c.bodyWidth()))
	// Se rellena el cuerpo para que la ayuda quede abajo.
	lines := strings.Count(body, "\n") + 1
	pad := a.c.h - 3 - lines
	if pad < 0 {
		pad = 0
	}
	return head + "\n\n" + body + strings.Repeat("\n", pad) + "\n" + help
}

// ---------------------------------------------------------------------------
// Estilos

type styles struct {
	title, crumb, help, sel, dim, ok, warn, err, head, key, box, check lipgloss.Style
}

func newStyles() styles {
	accent := lipgloss.AdaptiveColor{Light: "#1d4ed8", Dark: "#60a5fa"}
	return styles{
		title: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(lipgloss.Color("#1d4ed8")),
		crumb: lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#475569", Dark: "#94a3b8"}),
		help:  lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#64748b", Dark: "#7c8798"}),
		sel:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		dim:   lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#64748b", Dark: "#8a94a6"}),
		ok:    lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#15803d", Dark: "#4ade80"}),
		warn:  lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#b45309", Dark: "#fbbf24"}),
		err:   lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#b91c1c", Dark: "#f87171"}),
		head:  lipgloss.NewStyle().Bold(true).Underline(true),
		key:   lipgloss.NewStyle().Bold(true),
		box:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1),
		check: lipgloss.NewStyle().Foreground(accent),
	}
}

// truncate corta s a w columnas (aprox.) con "…".
func truncate(s string, w int) string {
	if w <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}

// padRight rellena con espacios hasta w columnas.
func padRight(s string, w int) string {
	n := lipgloss.Width(s)
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// wrap parte un texto largo en líneas de ancho w.
func wrap(s string, w int) []string {
	if w < 10 {
		w = 10
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		line := ""
		for _, word := range words {
			for len([]rune(word)) > w {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				rw := []rune(word)
				out = append(out, string(rw[:w]))
				word = string(rw[w:])
			}
			if line == "" {
				line = word
			} else if len([]rune(line))+1+len([]rune(word)) <= w {
				line += " " + word
			} else {
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}

// textWidth devuelve el ancho visible (sin códigos de color).
func textWidth(s string) int { return lipgloss.Width(s) }
