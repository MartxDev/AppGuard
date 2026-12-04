package gui

import (
	"fmt"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/config"
	"appguard/internal/history"
	"appguard/internal/inventory"
)

// Pestañas de Actividad con el historial: informes de lo aplicado y copias
// del registro que se pueden restaurar.

// reportSummary resume un informe en una línea.
func reportSummary(r history.Report) string {
	var parts []string
	plural := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	plural(len(r.Killed), "proceso finalizado", "procesos finalizados")
	if r.Action == "space" {
		// En «Liberar espacio» se guardan los pasos hechos, no cada archivo.
		if len(r.Removed) > 0 {
			parts = append(parts, strings.Join(r.Removed, ", "))
		}
	} else {
		plural(len(r.Removed), "elemento borrado", "elementos borrados")
	}
	if r.Freed > 0 {
		parts = append(parts, inventory.HumanSize(r.Freed)+" liberados")
	}
	plural(len(r.Pending), "pendiente de reinicio", "pendientes de reinicio")
	plural(len(r.Errors), "error", "errores")
	plural(len(r.Remain), "resto sin borrar", "restos sin borrar")
	if len(parts) == 0 {
		return "No había nada que hacer."
	}
	return capitalize(strings.Join(parts, " · ")) + "."
}

func (v *activityView) reportList(gtx C) D {
	a := v.a
	q := fold(strings.TrimSpace(v.filter.Text()))
	var rs []history.Report
	for _, r := range v.reports {
		if q == "" || fuzzy(fold(r.Name+" "+reportSummary(r)), q) {
			rs = append(rs, r)
		}
	}
	return listFrame(gtx, func(gtx C) D {
		if len(rs) == 0 {
			return a.emptyState(gtx, icFile, "Sin informes",
				"Cada vez que apliques o desinstales una app desde AppGuard quedará aquí un informe: qué se borró y cuánto espacio se liberó.")
		}
		return material.List(a.th, &v.list).Layout(gtx, len(rs), func(gtx C, i int) D {
			r := rs[i]
			ic, col := icTrash, colAccent
			switch {
			case len(r.Errors) > 0 || len(r.Remain) > 0:
				ic, col = icAlert, colWarning
			case config.Action(r.Action) == config.ActionKill:
				ic, col = icZap, colWarning
			}
			title := r.Name + " — " + config.Action(r.Action).Label()
			if r.Action == "space" {
				ic, col, title = icDrive, colSuccess, r.Name
				if len(r.Errors) > 0 {
					col = colWarning
				}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.historyRow(gtx, ic, col, title, reportSummary(r), ago(r.Time), nil) }),
				layout.Rigid(func(gtx C) D { return rowLine(gtx, i, len(rs)) }),
			)
		})
	})
}

func (v *activityView) backupList(gtx C) D {
	a := v.a
	q := fold(strings.TrimSpace(v.filter.Text()))
	var bs []history.Backup
	for _, b := range v.backups {
		if q == "" || fuzzy(fold(b.Name+" "+strings.Join(b.Files, " ")), q) {
			bs = append(bs, b)
		}
	}
	for _, b := range bs {
		c := v.restoreBtn(b.Dir)
		if c.Clicked(gtx) && v.restoring == "" {
			v.askRestore(b)
		}
	}
	return listFrame(gtx, func(gtx C) D {
		if len(bs) == 0 {
			return a.emptyState(gtx, icUndo, "Sin copias del registro",
				"Antes de borrar una clave del registro, AppGuard guarda una copia .reg. Aquí podrás restaurarlas si algo deja de funcionar.")
		}
		return material.List(a.th, &v.list).Layout(gtx, len(bs), func(gtx C, i int) D {
			b := bs[i]
			n := len(b.Files)
			keys := make([]string, 0, 3)
			for j, f := range b.Files {
				if j == 3 {
					keys = append(keys, fmt.Sprintf("y %d más", n-3))
					break
				}
				keys = append(keys, history.KeyName(f))
			}
			title := fmt.Sprintf("%s — %d %s", b.Name, n, map[bool]string{true: "clave", false: "claves"}[n == 1])
			action := func(gtx C) D {
				if v.restoring == b.Dir {
					return a.spinner(gtx, 16, colAccent)
				}
				return a.button(gtx, v.restoreBtn(b.Dir), "Restaurar…", btnOpts{icon: icUndo, small: true, disabled: v.restoring != ""})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.historyRow(gtx, icUndo, colAccent, title, strings.Join(keys, " · "), ago(b.Time), action)
				}),
				layout.Rigid(func(gtx C) D { return rowLine(gtx, i, len(bs)) }),
			)
		})
	})
}

func (v *activityView) restoreBtn(dir string) *widget.Clickable {
	if v.restoreBtns == nil {
		v.restoreBtns = map[string]*widget.Clickable{}
	}
	c := v.restoreBtns[dir]
	if c == nil {
		c = new(widget.Clickable)
		v.restoreBtns[dir] = c
	}
	return c
}

func (v *activityView) askRestore(b history.Backup) {
	a := v.a
	body := fmt.Sprintf("Se volverán a importar en el registro las %d claves que AppGuard borró de %s (%s). "+
		"Si la app sigue vigilada, el servicio podría volver a borrarlas: desbloquéala antes si quieres recuperarla.", len(b.Files), b.Name, ago(b.Time))
	a.confirm("¿Restaurar la copia del registro?", body, "Restaurar", false, "", func(bool) {
		v.restoring = b.Dir
		a.async(func() func() {
			errs := a.b.RestoreBackup(b)
			return func() {
				v.restoring = ""
				if len(errs) > 0 {
					a.toast(toastError, "No se pudo restaurar todo", strings.Join(errs, "\n"))
					return
				}
				a.toast(toastSuccess, "Copia restaurada", fmt.Sprintf("Se han restaurado las claves de %s.", b.Name))
			}
		})
	})
}

// historyRow es una fila con icono, título, detalle, fecha y una acción.
func (a *App) historyRow(gtx C, ic iconName, col color.NRGBA, title, body, when string, action layout.Widget) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Background{}.Layout(gtx,
					func(gtx C) D { return frame(gtx, alpha(col, 0x1c), color0, 6) },
					func(gtx C) D { return layout.UniformInset(6).Layout(gtx, iconW(ic, 14, col)) })
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeBody, color: colText, lines: 1}, title)
					}),
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, lines: 2}, body)
					}),
				)
			}),
			layout.Rigid(spacer(12, 0)),
			layout.Rigid(a.label(when, sizeSmall, colPlaceholder)),
			layout.Rigid(func(gtx C) D {
				if action == nil {
					return D{}
				}
				return layout.Inset{Left: 12}.Layout(gtx, action)
			}),
		)
	})
}

func rowLine(gtx C, i, n int) D {
	if i == n-1 {
		return D{}
	}
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D { return hline(gtx, colBorderSoft) })
}
