package gui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"appguard/internal/inventory"
	"appguard/internal/space"
)

// spaceSession es un análisis y lo que el usuario ha marcado en él.
type spaceSession struct {
	rep *space.Report
	sel space.Selection
}

func newSpaceSession(rep *space.Report) *spaceSession {
	return &spaceSession{rep: rep, sel: space.NewSelection(rep)}
}

// size es un tamaño legible; approx le pone delante «≈».
func size(n int64, approx bool) string {
	s := inventory.HumanSize(n)
	if approx {
		return "≈ " + s
	}
	return s
}

// tierColor es el color de cada nivel.
func tierColor(t space.Tier) color.NRGBA {
	switch t {
	case space.TierSafe:
		return colSuccess
	case space.TierReview:
		return colWarning
	}
	return colInfo
}

// catIcon es el icono de una categoría.
func catIcon(name string) iconName {
	switch name {
	case "trash":
		return icTrash
	case "temp":
		return icClock
	case "image":
		return icImage
	case "bug":
		return icAlert
	case "update":
		return icRefresh
	case "windows":
		return icMonitor
	case "globe":
		return icGlobe
	case "apps":
		return icGrid
	case "code":
		return icCode
	case "docker":
		return icDocker
	case "package":
		return icPackage
	case "download":
		return icDownload
	case "restore":
		return icUndo
	case "file":
		return icFile
	case "folder":
		return icFolder
	case "copy":
		return icCopy
	case "power":
		return icMoon
	}
	return icDrive
}

// ---------------------------------------------------------------------------
// Elegir disco

type spaceHomeView struct {
	a       *App
	vols    []space.Volume
	loading bool
	err     string
	sel     string // raíz elegida
	volBtns map[string]*widget.Clickable
	mode    space.Mode
	quick   widget.Clickable
	full    widget.Clickable
	scan    widget.Clickable
	last    widget.Clickable
	reload  widget.Clickable
	list    widget.List
}

func newSpaceHome(a *App) *spaceHomeView {
	v := &spaceHomeView{a: a, volBtns: map[string]*widget.Clickable{}, mode: space.Quick}
	return v
}

func (v *spaceHomeView) Title() string { return "Liberar espacio" }
func (v *spaceHomeView) OnShow()       { v.load() }

func (v *spaceHomeView) load() {
	a := v.a
	if v.loading {
		return
	}
	v.loading = true
	a.async(func() func() {
		vols, err := a.b.Volumes()
		return func() {
			v.loading, v.vols = false, vols
			v.err = ""
			if err != nil {
				v.err = err.Error()
			}
			found := false
			for _, x := range vols {
				found = found || x.Root == v.sel
			}
			if !found {
				v.sel = ""
				for _, x := range vols {
					if x.System {
						v.sel = x.Root
					}
				}
				if v.sel == "" && len(vols) > 0 {
					v.sel = vols[0].Root
				}
			}
		}
	})
}

func (v *spaceHomeView) volume() (space.Volume, bool) {
	for _, x := range v.vols {
		if x.Root == v.sel {
			return x, true
		}
	}
	return space.Volume{}, false
}

func (v *spaceHomeView) btn(root string) *widget.Clickable {
	c := v.volBtns[root]
	if c == nil {
		c = new(widget.Clickable)
		v.volBtns[root] = c
	}
	return c
}

func (v *spaceHomeView) Layout(gtx C) D {
	a := v.a
	for _, x := range v.vols {
		if v.btn(x.Root).Clicked(gtx) {
			v.sel = x.Root
		}
	}
	if v.quick.Clicked(gtx) {
		v.mode = space.Quick
	}
	if v.full.Clicked(gtx) {
		v.mode = space.Full
	}
	if v.reload.Clicked(gtx) {
		v.load()
	}
	vol, ok := v.volume()
	if v.scan.Clicked(gtx) && ok {
		a.push(newSpaceScan(a, vol, v.mode))
	}
	if v.last.Clicked(gtx) && ok {
		if s := a.spaceLast[vol.Root]; s != nil {
			a.push(newSpaceResults(a, s))
		}
	}
	items := []layout.Widget{
		a.header("Liberar espacio", "Elige un disco y AppGuard te dice cuánto puedes liberar: lo que se borra sin riesgo, lo que conviene revisar y lo que solo decides tú.",
			layout.Rigid(func(gtx C) D { return a.button(gtx, &v.reload, "", btnOpts{kind: btnGhost, icon: icRefresh}) })),
	}
	if v.err != "" {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colError, icAlert, "No se pudieron leer los discos", v.err) })
		})
	}
	items = append(items, a.sectionTitle("Disco"), v.volumes, gap(22), a.sectionTitle("Tipo de análisis"), v.modes, gap(18))
	if ok && space.IsLow(vol.Total, vol.Free) {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
				return a.callout(gtx, colWarning, icAlert, "A "+vol.Letter()+" le queda poco espacio",
					fmt.Sprintf("Solo %s libres. Windows y las apps empiezan a fallar cuando el disco se llena.", inventory.HumanSize(vol.Free)))
			})
		})
	}
	items = append(items, func(gtx C) D {
		return a.callout(gtx, colAccent, icShield, "Analizar no borra nada",
			"Nada se toca hasta que revises lo encontrado y pulses Liberar. Tus archivos van a la Papelera por defecto y solo se limpian ubicaciones conocidas.")
	}, gap(18), v.actions)
	return a.scrollPage(gtx, &v.list, items...)
}

func (v *spaceHomeView) volumes(gtx C) D {
	a := v.a
	if v.loading && len(v.vols) == 0 {
		return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D { return a.spinner(gtx, 20, colAccent) })
	}
	if len(v.vols) == 0 {
		return a.callout(gtx, colWarning, icDrive, "No hay discos", "No se ha encontrado ningún disco fijo ni extraíble.")
	}
	var ws []layout.Widget
	for _, x := range v.vols {
		ws = append(ws, func(gtx C) D { return v.volCard(gtx, x) })
	}
	return grid(gtx, columns(gtx, 260, 3), 12, 12, ws...)
}

func driveText(n int64) string {
	const tb = 1 << 40
	if n >= tb {
		return strings.Replace(fmt.Sprintf("%.1f TB", float64(n)/tb), ".", ",", 1)
	}
	return inventory.HumanSize(n)
}

func (v *spaceHomeView) volCard(gtx C, x space.Volume) D {
	a := v.a
	c := v.btn(x.Root)
	on := x.Root == v.sel
	low := space.IsLow(x.Total, x.Free)
	return c.Layout(gtx, func(gtx C) D {
		bg, border := colSurface, colBorder
		switch {
		case on:
			bg, border = alpha(colAccent, 0x14), colAccent
		case c.Hovered():
			bg = colHover
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				d := frame(gtx, bg, border, 12)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			},
			func(gtx C) D {
				return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					kind := x.Media
					if kind == "" {
						kind = "Disco"
					}
					if x.Removable {
						kind = "Extraíble"
					}
					sub := kind + " · " + x.FS + " · " + driveText(x.Total)
					if x.System {
						sub += " · Windows"
					}
					barCol := colAccent
					if low {
						barCol = colWarning
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(iconTile(icDrive, colAccent, 34, 18)),
								layout.Rigid(spacer(12, 0)),
								layout.Flexed(1, func(gtx C) D {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx C) D {
											return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
												layout.Rigid(func(gtx C) D {
													return a.text(gtx, textStyle{size: sizeH2, color: colText, weight: font.Bold, lines: 1}, x.Letter())
												}),
												layout.Rigid(spacer(8, 0)),
												layout.Flexed(1, a.label(x.Label, sizeBody, colMuted)),
											)
										}),
										layout.Rigid(a.label(sub, sizeSmall, colPlaceholder)),
									)
								}),
								layout.Rigid(func(gtx C) D {
									if !low {
										return D{}
									}
									return a.pill(gtx, "Poco espacio", colWarning)
								}),
							)
						}),
						layout.Rigid(gap(14)),
						layout.Rigid(func(gtx C) D {
							used := float32(0)
							if x.Total > 0 {
								used = float32(x.Used()) / float32(x.Total)
							}
							return progressBarCol(gtx, used, false, barCol)
						}),
						layout.Rigid(gap(10)),
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return a.text(gtx, textStyle{size: sizeLarge, color: colText, weight: font.SemiBold, lines: 1}, driveText(x.Free))
								}),
								layout.Rigid(spacer(6, 0)),
								layout.Rigid(a.label("libres de "+driveText(x.Total), sizeSmall, colMuted)),
							)
						}),
						layout.Rigid(func(gtx C) D {
							last := "Sin analizar en esta sesión"
							if s := a.spaceLast[x.Root]; s != nil {
								last = "Último análisis: " + ago(s.rep.Ended)
							}
							return layout.Inset{Top: 4}.Layout(gtx, a.label(last, sizeXS, colPlaceholder))
						}),
					)
				})
			})
	})
}

func (v *spaceHomeView) modes(gtx C) D {
	a := v.a
	return grid(gtx, columns(gtx, 320, 2), 12, 12,
		func(gtx C) D {
			return a.radioCard(gtx, &v.quick, v.mode == space.Quick, icZap, "Rápido",
				"Papelera, temporales, cachés de navegadores y apps, Windows Update, desarrollo y Docker. Normalmente menos de un par de minutos.")
		},
		func(gtx C) D {
			return a.radioCard(gtx, &v.full, v.mode == space.Full, icSearch, "Completo",
				"Además recorre todo el disco: archivos grandes, carpetas pesadas sin uso, duplicados y dependencias de proyectos parados. Varios minutos.")
		},
	)
}

func (v *spaceHomeView) actions(gtx C) D {
	a := v.a
	vol, ok := v.volume()
	label := "Analizar"
	if ok {
		label = "Analizar " + vol.Letter()
	}
	var cs []layout.FlexChild
	cs = append(cs, layout.Rigid(func(gtx C) D {
		return a.button(gtx, &v.scan, label, btnOpts{kind: btnPrimary, icon: icSearch, disabled: !ok})
	}))
	if ok && a.spaceLast[vol.Root] != nil {
		cs = append(cs, layout.Rigid(spacer(8, 0)), layout.Rigid(func(gtx C) D {
			return a.button(gtx, &v.last, "Ver el último análisis", btnOpts{icon: icList})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, cs...)
}

// ---------------------------------------------------------------------------
// Análisis en curso

type spaceScanView struct {
	a       *App
	vol     space.Volume
	mode    space.Mode
	prog    space.Progress
	started time.Time
	done    bool
	err     string
	cancel  context.CancelFunc
	stop    widget.Clickable
	back    widget.Clickable
	list    widget.List
}

func newSpaceScan(a *App, vol space.Volume, mode space.Mode) *spaceScanView {
	v := &spaceScanView{a: a, vol: vol, mode: mode, started: time.Now()}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	a.async(func() func() {
		rep, err := a.b.ScanSpace(ctx, space.ScanOptions{Root: vol.Root, Mode: mode}, func(p space.Progress) {
			a.post(func() { v.prog = p })
		})
		return func() {
			v.done = true
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					v.err = "Análisis cancelado."
				} else {
					v.err = err.Error()
				}
				return
			}
			s := newSpaceSession(rep)
			if a.spaceLast == nil {
				a.spaceLast = map[string]*spaceSession{}
			}
			a.spaceLast[vol.Root] = s
			v.replaceWith(newSpaceResults(a, s))
		}
	})
	return v
}

// replaceWith pone los resultados en lugar de esta pantalla (volver atrás
// desde ellos lleva a elegir disco, no a un análisis terminado).
func (v *spaceScanView) replaceWith(next View) {
	a := v.a
	sec := a.sections[a.sectionIndex("space")]
	for i, x := range sec.stack {
		if x == View(v) {
			sec.stack[i] = next
			if a.section() == sec && i == len(sec.stack)-1 {
				a.showTop()
			}
			return
		}
	}
}

func (v *spaceScanView) Title() string { return "Analizando " + v.vol.Letter() }
func (v *spaceScanView) Busy() bool    { return !v.done }

func (v *spaceScanView) Layout(gtx C) D {
	a := v.a
	if v.stop.Clicked(gtx) && !v.done {
		v.cancel()
	}
	if v.back.Clicked(gtx) && v.done {
		a.pop()
	}
	mode := "Análisis rápido"
	if v.mode == space.Full {
		mode = "Análisis completo"
	}
	items := []layout.Widget{
		a.header("Analizando "+v.vol.Letter(), mode+" · no se borra nada mientras tanto"),
		func(gtx C) D {
			n := len(v.prog.Phases)
			frac := float32(0)
			if n > 0 {
				frac = (float32(v.prog.Current) + 0.4) / float32(n)
			}
			if v.err != "" {
				return progressBarCol(gtx, 1, false, colWarning)
			}
			return progressBarCol(gtx, frac, false, colAccent)
		},
		gap(18),
		v.summary,
		gap(16),
		v.phases,
		gap(16),
	}
	if v.err != "" {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colWarning, icAlert, "", v.err) })
		}, func(gtx C) D { return a.button(gtx, &v.back, "Volver", btnOpts{icon: icArrowL}) })
	} else {
		items = append(items, func(gtx C) D { return a.button(gtx, &v.stop, "Cancelar", btnOpts{icon: icX, disabled: v.done}) })
	}
	return a.scrollPage(gtx, &v.list, items...)
}

func (v *spaceScanView) summary(gtx C) D {
	a := v.a
	metric := func(value, label string, col color.NRGBA) layout.Widget {
		return func(gtx C) D {
			return panel(gtx, colSurface, colBorder, 12, 14, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.text(gtx, textStyle{size: unit.Sp(22), color: col, weight: font.Bold, lines: 1}, value)
					}),
					layout.Rigid(a.label(label, sizeSmall, colMuted)),
				)
			})
		}
	}
	el := time.Since(v.started).Round(time.Second)
	return grid(gtx, columns(gtx, 180, 3), 10, 10,
		metric(size(v.prog.Found, false), "encontrado que se puede liberar", colSuccess),
		metric(fmt.Sprintf("%d", v.prog.Files), "archivos revisados", colText),
		metric(el.String(), "transcurrido", colText),
	)
}

func (v *spaceScanView) phases(gtx C) D {
	a := v.a
	var rows []layout.FlexChild
	for i, p := range v.prog.Phases {
		running := !v.done && i == v.prog.Current
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 9, Bottom: 9, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						sz := gtx.Dp(18)
						gtx.Constraints = layout.Exact(image.Pt(sz, sz))
						switch {
						case p.Done:
							return layout.Center.Layout(gtx, iconW(icCheck, 15, colSuccess))
						case running:
							return a.spinner(gtx, 16, colAccent)
						}
						return layout.Center.Layout(gtx, func(gtx C) D { return dot(gtx, colBorderStrong, 7) })
					}),
					layout.Rigid(spacer(12, 0)),
					layout.Flexed(1, func(gtx C) D {
						col := colMuted
						if p.Done || running {
							col = colText
						}
						return a.text(gtx, textStyle{size: sizeBody, color: col, lines: 1}, p.Name)
					}),
					layout.Rigid(func(gtx C) D {
						if !p.Done && !running {
							return a.label("—", sizeSmall, colPlaceholder)(gtx)
						}
						return a.label(size(p.Found, false), sizeSmall, colMuted)(gtx)
					}),
				)
			})
		}))
		if i < len(v.prog.Phases)-1 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return listFrame(gtx, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
		}),
		layout.Rigid(func(gtx C) D {
			if v.prog.Path == "" || v.done {
				return D{}
			}
			return layout.Inset{Top: 10}.Layout(gtx, a.mono(v.prog.Path, colPlaceholder, 1))
		}),
	)
}
