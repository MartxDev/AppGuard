package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// pickItem es un elemento de una lista seleccionable.
type pickItem struct {
	Title    string
	Right    string   // columna secundaria
	Detail   []string // se muestra abajo cuando el elemento está enfocado
	Tag      string   // etiqueta corta coloreada ("oculto", "Store"...)
	Selected bool
	Value    any
}

func (it *pickItem) search() string {
	return strings.ToLower(it.Title + " " + it.Right + " " + it.Tag + " " + strings.Join(it.Detail, " "))
}

// pickList es una lista con filtro al escribir y selección simple o múltiple.
type pickList struct {
	c          *ctx
	items      []*pickItem
	visible    []int
	cursor     int
	offset     int
	multi      bool
	withFilter bool
	filter     textinput.Model
	empty      string
	detailRows int
}

func newPickList(c *ctx, multi, withFilter bool, empty string) pickList {
	ti := textinput.New()
	ti.Prompt = "Buscar: "
	ti.Placeholder = "escribe para filtrar…"
	ti.CharLimit = 80
	ti.Width = 50
	if withFilter {
		ti.Focus()
	}
	return pickList{c: c, multi: multi, withFilter: withFilter, filter: ti, empty: empty, detailRows: 4}
}

func (l *pickList) SetItems(items []*pickItem) {
	var cur *pickItem
	if it := l.Current(); it != nil {
		cur = it
	}
	l.items = items
	l.refilter()
	if cur != nil {
		for i, idx := range l.visible {
			if l.items[idx].Title == cur.Title && l.items[idx].Right == cur.Right {
				l.cursor = i
			}
		}
	}
	l.clamp()
}

func (l *pickList) refilter() {
	q := strings.Fields(strings.ToLower(l.filter.Value()))
	l.visible = l.visible[:0]
	for i, it := range l.items {
		s := it.search()
		ok := true
		for _, w := range q {
			if !strings.Contains(s, w) {
				ok = false
				break
			}
		}
		if ok {
			l.visible = append(l.visible, i)
		}
	}
	l.clamp()
}

func (l *pickList) rows() int {
	h := l.c.bodyHeight() - l.detailRows - 2
	if l.withFilter {
		h -= 2
	}
	if h < 3 {
		h = 3
	}
	return h
}

func (l *pickList) clamp() {
	if l.cursor >= len(l.visible) {
		l.cursor = len(l.visible) - 1
	}
	if l.cursor < 0 {
		l.cursor = 0
	}
	r := l.rows()
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+r {
		l.offset = l.cursor - r + 1
	}
	if l.offset < 0 {
		l.offset = 0
	}
}

// Current devuelve el elemento enfocado.
func (l *pickList) Current() *pickItem {
	if l.cursor < 0 || l.cursor >= len(l.visible) {
		return nil
	}
	return l.items[l.visible[l.cursor]]
}

// Selected devuelve los marcados (multi) o el actual.
func (l *pickList) Selected() []*pickItem {
	var out []*pickItem
	for _, it := range l.items {
		if it.Selected {
			out = append(out, it)
		}
	}
	if len(out) == 0 {
		if c := l.Current(); c != nil {
			out = append(out, c)
		}
	}
	return out
}

func (l *pickList) countSelected() int {
	n := 0
	for _, it := range l.items {
		if it.Selected {
			n++
		}
	}
	return n
}

// Update procesa teclas de navegación y filtro. Devuelve true si la consumió.
func (l *pickList) Update(msg tea.Msg) (bool, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return false, nil
	}
	switch k.String() {
	case "up", "ctrl+p":
		l.cursor--
	case "down", "ctrl+n":
		l.cursor++
	case "pgup":
		l.cursor -= l.rows()
	case "pgdown":
		l.cursor += l.rows()
	case "home":
		l.cursor = 0
	case "end":
		l.cursor = len(l.visible) - 1
	case " ":
		if l.multi {
			if it := l.Current(); it != nil {
				it.Selected = !it.Selected
				l.cursor++
			}
			break
		}
		fallthrough
	default:
		if !l.withFilter || k.Type == tea.KeyEnter || k.Type == tea.KeyEsc || k.Type == tea.KeyTab {
			return false, nil
		}
		before := l.filter.Value()
		var cmd tea.Cmd
		l.filter, cmd = l.filter.Update(msg)
		if l.filter.Value() != before {
			l.cursor = 0
			l.refilter()
		}
		return true, cmd
	}
	l.clamp()
	return true, nil
}

func (l *pickList) View() string {
	st := l.c.st
	w := l.c.bodyWidth()
	var b strings.Builder
	if l.withFilter {
		b.WriteString(l.filter.View() + "\n\n")
	}
	if len(l.visible) == 0 {
		b.WriteString(st.dim.Render("  " + l.empty))
		b.WriteString(strings.Repeat("\n", l.rows()))
	} else {
		r := l.rows()
		end := l.offset + r
		if end > len(l.visible) {
			end = len(l.visible)
		}
		titleW := w * 45 / 100
		if titleW < 20 {
			titleW = 20
		}
		for i := l.offset; i < end; i++ {
			it := l.items[l.visible[i]]
			cursor := "  "
			if i == l.cursor {
				cursor = st.sel.Render("› ")
			}
			box := ""
			if l.multi {
				box = "[ ] "
				if it.Selected {
					box = st.check.Render("[x] ")
				}
			}
			title := truncate(it.Title, titleW)
			if i == l.cursor {
				title = st.sel.Render(title)
			}
			line := cursor + box + padRight(title, titleW)
			if it.Tag != "" {
				line += " " + st.warn.Render("["+it.Tag+"]")
			}
			rest := w - textWidth(line) - 2
			if rest > 5 && it.Right != "" {
				line += "  " + st.dim.Render(truncate(it.Right, rest))
			}
			b.WriteString(line + "\n")
		}
		for i := end - l.offset; i < r; i++ {
			b.WriteString("\n")
		}
	}
	// Pie: posición y detalle del elemento.
	pos := fmt.Sprintf("%d/%d", l.cursor+1, len(l.visible))
	if len(l.visible) == 0 {
		pos = "0/0"
	}
	if l.multi {
		pos += fmt.Sprintf(" · %d marcados", l.countSelected())
	}
	b.WriteString(st.dim.Render(pos) + "\n")
	if it := l.Current(); it != nil {
		for i := 0; i < l.detailRows; i++ {
			if i < len(it.Detail) {
				b.WriteString(st.dim.Render(truncate(it.Detail[i], w)))
			}
			if i < l.detailRows-1 {
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}
