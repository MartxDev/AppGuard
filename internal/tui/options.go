package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// option es una opción de un menú vertical.
type option struct {
	Label    string
	Desc     string
	Disabled bool
	Do       func() tea.Cmd
}

// optionList es un menú vertical sencillo (↑/↓ + Enter, o número).
type optionList struct {
	c      *ctx
	opts   []option
	cursor int
}

func (o *optionList) set(opts []option) {
	o.opts = opts
	if o.cursor >= len(opts) {
		o.cursor = len(opts) - 1
	}
	if o.cursor < 0 {
		o.cursor = 0
	}
	o.skipDisabled(1)
}

func (o *optionList) skipDisabled(dir int) {
	for i := 0; i < len(o.opts) && o.opts[o.cursor].Disabled; i++ {
		o.cursor = (o.cursor + dir + len(o.opts)) % len(o.opts)
	}
}

// Update devuelve (consumida, cmd).
func (o *optionList) Update(msg tea.Msg) (bool, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok || len(o.opts) == 0 {
		return false, nil
	}
	switch s := k.String(); s {
	case "up", "k", "shift+tab":
		o.cursor = (o.cursor - 1 + len(o.opts)) % len(o.opts)
		o.skipDisabled(-1)
	case "down", "j", "tab":
		o.cursor = (o.cursor + 1) % len(o.opts)
		o.skipDisabled(1)
	case "enter":
		if op := o.opts[o.cursor]; !op.Disabled && op.Do != nil {
			return true, op.Do()
		}
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
			i := int(s[0] - '1')
			if i < len(o.opts) && !o.opts[i].Disabled {
				o.cursor = i
				if o.opts[i].Do != nil {
					return true, o.opts[i].Do()
				}
			}
		}
		return false, nil
	}
	return true, nil
}

func (o *optionList) View() string {
	st := o.c.st
	w := o.c.bodyWidth()
	var b strings.Builder
	for i, op := range o.opts {
		num := string(rune('1'+i)) + ". "
		if i >= 9 {
			num = "   "
		}
		label := num + op.Label
		switch {
		case op.Disabled:
			b.WriteString("  " + st.dim.Render(label))
		case i == o.cursor:
			b.WriteString(st.sel.Render("› " + label))
		default:
			b.WriteString("  " + label)
		}
		b.WriteString("\n")
		if op.Desc != "" {
			for _, l := range wrap(op.Desc, w-6) {
				b.WriteString("     " + st.dim.Render(l) + "\n")
			}
		}
		if i < len(o.opts)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}
