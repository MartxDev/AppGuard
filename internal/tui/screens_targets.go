package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"appguard/internal/config"
)

// ---------------------------------------------------------------------------
// Lista de apps vigiladas

type targetsScreen struct {
	id   int
	c    *ctx
	list pickList
	err  string
}

type targetsMsg struct {
	id    int
	cfg   *config.Config
	state *config.State
	err   error
}

func (m targetsMsg) to() int { return m.id }

func newTargets(c *ctx) *targetsScreen {
	t := &targetsScreen{id: c.newID(), c: c}
	t.list = newPickList(c, false, true, "Todavía no hay apps vigiladas. Vuelve y elige \"Añadir una app a bloquear\".")
	return t
}

func (t *targetsScreen) ID() int       { return t.id }
func (t *targetsScreen) Title() string { return "Apps vigiladas" }
func (t *targetsScreen) Help() string {
	return "escribe para buscar · ↑/↓ moverse · Enter abrir · Esc volver"
}
func (t *targetsScreen) load() tea.Cmd {
	id, b := t.id, t.c.b
	return func() tea.Msg {
		cfg, err := b.LoadConfig()
		return targetsMsg{id: id, cfg: cfg, state: b.LoadState(), err: err}
	}
}
func (t *targetsScreen) Init() tea.Cmd { return t.load() }

func ago(tm time.Time) string {
	if tm.IsZero() {
		return "nunca"
	}
	d := time.Since(tm)
	switch {
	case d < time.Minute:
		return "hace un momento"
	case d < time.Hour:
		return fmt.Sprintf("hace %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("hace %d h", int(d.Hours()))
	}
	return tm.Format("02/01/2006 15:04")
}

func (t *targetsScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case focusMsg:
		return t, t.load()
	case targetsMsg:
		if v.err != nil {
			t.err = v.err.Error()
			return t, nil
		}
		var items []*pickItem
		for _, tg := range v.cfg.Targets {
			st := v.state.Get(tg.ID)
			short := "finalizar"
			if tg.Action == config.ActionRemove {
				short = "desinstalar+bloquear"
			}
			tag := ""
			if !tg.Enabled {
				tag = "pausado"
			}
			it := &pickItem{
				Title: tg.DisplayName, Tag: tag, Value: tg,
				Right: fmt.Sprintf("%s · %d finalizados · última detección %s", short, st.Kills, ago(st.LastDetected)),
			}
			it.Detail = []string{
				fmt.Sprintf("Aplicado %d veces, la última %s", st.Enforcements, ago(st.LastEnforce)),
			}
			if len(st.PendingReboot) > 0 {
				it.Detail = append(it.Detail, fmt.Sprintf("%d elementos pendientes de reinicio", len(st.PendingReboot)))
			}
			if st.LastError != "" {
				it.Detail = append(it.Detail, "Último error: "+st.LastError)
			}
			items = append(items, it)
		}
		t.list.SetItems(items)
	case tea.KeyMsg:
		switch v.String() {
		case "esc":
			return t, pop()
		case "enter":
			if it := t.list.Current(); it != nil {
				return t, push(newDetail(t.c, it.Value.(config.Target)))
			}
			return t, nil
		}
		_, cmd := t.list.Update(msg)
		return t, cmd
	}
	return t, nil
}

func (t *targetsScreen) View() string {
	if t.err != "" {
		return t.c.st.err.Render("Error: " + t.err)
	}
	return t.list.View()
}

// ---------------------------------------------------------------------------
// Detalle de un objetivo

type detailScreen struct {
	id    int
	c     *ctx
	t     config.Target
	state *config.TargetState
	ol    optionList
	ask   bool
	msg   string
}

type detailMsg struct {
	id  int
	t   config.Target
	st  *config.TargetState
	msg string
}

func (m detailMsg) to() int { return m.id }

func newDetail(c *ctx, t config.Target) *detailScreen {
	d := &detailScreen{id: c.newID(), c: c, t: t, state: &config.TargetState{}, ol: optionList{c: c}}
	d.build()
	return d
}

func (d *detailScreen) build() {
	c, t := d.c, d.t
	pause := "Pausar la vigilancia"
	if !t.Enabled {
		pause = "Reanudar la vigilancia"
	}
	d.ol.set([]option{
		{Label: "Aplicar ahora", Desc: t.Action.Label(), Do: func() tea.Cmd { return push(newProgress(c, t, modeApply, false)) }},
		{Label: "Simulación (no cambia nada)", Do: func() tea.Cmd { return push(newProgress(c, t, modeDry, false)) }},
		{Label: "Editar", Desc: "Cambiar la acción, los bloqueos o lo que se incluye.",
			Do: func() tea.Cmd { return push(newReview(c, Proposal{Target: t}, true)) }},
		{Label: pause, Do: func() tea.Cmd { return d.togglePause() }},
		{Label: "Desbloquear y quitar de la lista", Desc: "Quita IFEO y las carpetas bloqueadas; deja de vigilarla (no reinstala nada).",
			Do: func() tea.Cmd { d.ask = true; return nil }},
		{Label: "Volver", Do: pop},
	})
}

func (d *detailScreen) togglePause() tea.Cmd {
	id, b, t := d.id, d.c.b, d.t
	return func() tea.Msg {
		cfg, err := b.LoadConfig()
		if err != nil {
			return detailMsg{id: id, t: t, msg: "Error: " + err.Error()}
		}
		ct := cfg.Find(t.ID)
		if ct == nil {
			return detailMsg{id: id, t: t, msg: "El objetivo ya no existe"}
		}
		ct.Enabled = !ct.Enabled
		if err := b.SaveConfig(cfg); err != nil {
			return detailMsg{id: id, t: t, msg: "Error: " + err.Error()}
		}
		_ = b.NotifyService()
		m := "✓ Vigilancia reanudada"
		if !ct.Enabled {
			m = "✓ Vigilancia en pausa"
		}
		return detailMsg{id: id, t: *ct, st: b.LoadState().Get(ct.ID), msg: m}
	}
}

func (d *detailScreen) ID() int       { return d.id }
func (d *detailScreen) Title() string { return d.t.DisplayName }
func (d *detailScreen) Help() string  { return "↑/↓ moverse · Enter elegir · Esc volver" }
func (d *detailScreen) reload() tea.Cmd {
	id, b, t := d.id, d.c.b, d.t
	return func() tea.Msg {
		cfg, err := b.LoadConfig()
		if err == nil {
			if ct := cfg.Find(t.ID); ct != nil {
				t = *ct
			}
		}
		return detailMsg{id: id, t: t, st: b.LoadState().Get(t.ID)}
	}
}
func (d *detailScreen) Init() tea.Cmd { return d.reload() }
func (d *detailScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch v := msg.(type) {
	case focusMsg:
		return d, d.reload()
	case detailMsg:
		d.t = v.t
		if v.st != nil {
			d.state = v.st
		}
		if v.msg != "" {
			d.msg = v.msg
		}
		d.build()
	case tea.KeyMsg:
		if d.ask {
			d.ask = false
			if s := v.String(); s == "s" || s == "S" || s == "y" || s == "Y" {
				return d, push(newProgress(d.c, d.t, modeUnblock, false))
			}
			return d, nil
		}
		if v.String() == "esc" {
			return d, pop()
		}
		_, cmd := d.ol.Update(msg)
		return d, cmd
	}
	return d, nil
}

func (d *detailScreen) View() string {
	st := d.c.st
	var b strings.Builder
	b.WriteString(summary(d.c, d.t))
	if !d.t.Enabled {
		b.WriteString(st.warn.Render("En pausa: no se vigila.") + "\n")
	}
	s := d.state
	b.WriteString(st.dim.Render(fmt.Sprintf("Procesos finalizados: %d · Aplicado %d veces · Última detección: %s",
		s.Kills, s.Enforcements, ago(s.LastDetected))) + "\n")
	if len(s.LastEvidence) > 0 {
		b.WriteString(st.dim.Render("Último rastro: "+truncate(strings.Join(s.LastEvidence, "; "), d.c.bodyWidth()-16)) + "\n")
	}
	if len(s.PendingReboot) > 0 {
		b.WriteString(st.warn.Render(fmt.Sprintf("%d elementos se borrarán al reiniciar", len(s.PendingReboot))) + "\n")
	}
	if s.LastError != "" {
		b.WriteString(st.err.Render("Último error: "+truncate(s.LastError, d.c.bodyWidth()-16)) + "\n")
	}
	var rules []string
	for _, r := range d.t.ProcessRules {
		rules = append(rules, r.String())
	}
	if len(rules) > 0 {
		b.WriteString(st.dim.Render("Reglas: "+truncate(strings.Join(rules, " | "), d.c.bodyWidth()-10)) + "\n")
	}
	b.WriteString("\n" + d.ol.View())
	if d.ask {
		b.WriteString("\n" + st.warn.Render("¿Quitar los bloqueos y dejar de vigilar "+d.t.DisplayName+"? (s/N)"))
	}
	if d.msg != "" {
		b.WriteString("\n" + d.msg)
	}
	return b.String()
}
