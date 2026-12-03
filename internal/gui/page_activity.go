package gui

import (
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/events"
	"appguard/internal/history"
)

// activityView muestra los eventos del servicio, el registro y los bloqueos.
type activityView struct {
	a       *App
	tab     int
	tabs    [5]widget.Clickable
	list    widget.List
	evs     []events.Event
	logs    []string
	blocked []string
	err     string
	loading bool
	last    time.Time
	refresh widget.Clickable
	filter  widget.Editor

	reports     []history.Report
	backups     []history.Backup
	restoreBtns map[string]*widget.Clickable
	restoring   string // carpeta de la copia que se está restaurando
}

func newActivity(a *App) *activityView {
	v := &activityView{a: a}
	v.list.Axis = layout.Vertical
	v.filter.SingleLine = true
	return v
}

func (v *activityView) Title() string { return "Actividad" }
func (v *activityView) OnShow()       { v.load() }
func (v *activityView) Reload()       { v.load() }

func (v *activityView) load() {
	a := v.a
	if v.loading {
		return
	}
	v.loading = true
	a.async(func() func() {
		evs, _ := a.b.RecentEvents(300)
		logs, lerr := a.b.LogTail(600)
		bl, _ := a.b.BlockedTail(300)
		reps, _ := a.b.Reports(200)
		bks, _ := a.b.Backups()
		return func() {
			v.loading, v.last = false, time.Now()
			v.evs, v.logs, v.blocked = evs, logs, bl
			v.reports, v.backups = reps, bks
			v.err = ""
			if lerr != nil && len(logs) == 0 {
				v.err = "Aún no hay registro: " + lerr.Error()
			}
		}
	})
}

func (v *activityView) Layout(gtx C) D {
	a := v.a
	for i := range v.tabs {
		if v.tabs[i].Clicked(gtx) {
			v.tab = i
			v.list.Position = layout.Position{}
		}
	}
	for {
		if _, ok := v.filter.Update(gtx); !ok {
			break
		}
	}
	if v.refresh.Clicked(gtx) || (!v.loading && time.Since(v.last) > 4*time.Second) {
		v.load()
	}
	gtx.Execute(opInvalidateAt(time.Now().Add(4 * time.Second)))
	return layout.Inset{Top: 24, Left: 28, Right: 28, Bottom: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(a.header("Actividad", "Lo que ha hecho AppGuard. Se actualiza solo cada pocos segundos.")),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.segmented(gtx, v.tab, []segItem{
								{&v.tabs[0], icZap, "Eventos"},
								{&v.tabs[1], icFile, "Registro detallado"},
								{&v.tabs[2], icBan, "Aperturas bloqueadas"},
								{&v.tabs[3], icList, "Informes"},
								{&v.tabs[4], icUndo, "Copias del registro"},
							})
						}),
						layout.Rigid(spacer(12, 0)),
						layout.Flexed(1, func(gtx C) D { return a.input(gtx, &v.filter, "Filtrar…", icSearch) }),
						layout.Rigid(spacer(10, 0)),
						layout.Rigid(func(gtx C) D { return a.button(gtx, &v.refresh, "", btnOpts{icon: icRefresh}) }),
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				switch v.tab {
				case 1:
					return v.textList(gtx, v.logs, "El registro está vacío.")
				case 2:
					return v.textList(gtx, v.blocked, "Todavía no se ha impedido abrir ningún ejecutable.")
				case 3:
					return v.reportList(gtx)
				case 4:
					return v.backupList(gtx)
				}
				return v.eventList(gtx)
			}),
		)
	})
}

func (v *activityView) eventList(gtx C) D {
	a := v.a
	q := fold(strings.TrimSpace(v.filter.Text()))
	var evs []events.Event
	for i := len(v.evs) - 1; i >= 0; i-- {
		e := v.evs[i]
		if q == "" || fuzzy(fold(e.Title()+" "+e.Body()), q) {
			evs = append(evs, e)
		}
	}
	return listFrame(gtx, func(gtx C) D {
		if len(evs) == 0 {
			return a.emptyState(gtx, icCheck, "Sin eventos", "Cuando el servicio finalice procesos, elimine una reinstalación o impida abrir una app, aparecerá aquí.")
		}
		return material.List(a.th, &v.list).Layout(gtx, len(evs), func(gtx C, i int) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.eventRow(gtx, evs[i]) }),
				layout.Rigid(func(gtx C) D {
					if i == len(evs)-1 {
						return D{}
					}
					return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D { return hline(gtx, colBorderSoft) })
				}),
			)
		})
	})
}

func (v *activityView) textList(gtx C, lines []string, empty string) D {
	a := v.a
	q := fold(strings.TrimSpace(v.filter.Text()))
	var ls []string
	for i := len(lines) - 1; i >= 0; i-- {
		if q == "" || strings.Contains(fold(lines[i]), q) {
			ls = append(ls, lines[i])
		}
	}
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colLog, colBorderSoft, 8) },
		func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			if len(ls) == 0 {
				msg := empty
				if v.err != "" && v.tab == 1 {
					msg = v.err
				}
				return a.emptyState(gtx, icFile, "Nada que mostrar", msg)
			}
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
				return material.List(a.th, &v.list).Layout(gtx, len(ls), func(gtx C, i int) D {
					l := ls[i]
					col := colMuted
					switch {
					case strings.Contains(l, "[ERROR]") || strings.Contains(l, "✗"):
						col = colError
					case strings.Contains(l, "[AVISO]") || strings.Contains(l, "bloqueado"):
						col = colWarning
					case strings.Contains(l, "✓"):
						col = colSuccess
					}
					return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: col, mono: true}, l)
					})
				})
			})
		})
}
