package gui

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/brand"
)

// lineWriter convierte la salida de Install/Uninstall en líneas de la UI.
type lineWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		b := w.buf.Bytes()
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(b[:i]), "\r")
		w.buf.Next(i + 1)
		if strings.TrimSpace(line) != "" {
			w.emit(line)
		}
	}
	return len(p), nil
}

type wizardStage int

const (
	wizOptions wizardStage = iota
	wizWorking
	wizDone
	wizFailed
)

// setupWizard es el instalador (y la pantalla de desinstalación de AppGuard).
type setupWizard struct {
	a         *App
	uninstall bool
	keepData  bool
	stage     wizardStage
	err       string
	lines     []string
	list      widget.List

	desktop, tray widget.Bool

	installBtn, portableBtn, openBtn, closeBtn widget.Clickable
}

func newSetupWizard(a *App) *setupWizard {
	w := &setupWizard{a: a}
	w.desktop.Value, w.tray.Value = true, true
	w.list.Axis = layout.Vertical
	w.list.ScrollToEnd = true
	return w
}

func (w *setupWizard) writer() *lineWriter {
	return &lineWriter{emit: func(s string) { w.a.post(func() { w.lines = append(w.lines, s) }) }}
}

func (w *setupWizard) install() {
	a := w.a
	w.stage, w.lines, w.err = wizWorking, nil, ""
	o := SetupOptions{Desktop: w.desktop.Value, Tray: w.tray.Value}
	out := w.writer()
	a.async(func() func() {
		var err error
		if a.opts.Setup != nil {
			err = a.opts.Setup.Install(o, out)
		} else {
			for _, s := range []string{"Copiando AppGuard a Program Files…", "Registrando el servicio de vigilancia…", "Creando accesos directos…", "✓ AppGuard está instalado"} {
				out.Write([]byte(s + "\n"))
				time.Sleep(350 * time.Millisecond)
			}
		}
		return func() {
			if err != nil {
				w.stage, w.err = wizFailed, err.Error()
				return
			}
			w.stage = wizDone
			a.refreshGlobal()
		}
	})
}

// askSelfUninstall pide confirmación para desinstalar AppGuard.
func (a *App) askSelfUninstall() {
	a.confirm("¿Desinstalar AppGuard?",
		"Se quitan todos los bloqueos, el servicio, el icono de la bandeja, los accesos directos y el programa. Las apps que bloqueaste podrán volver a instalarse.",
		"Desinstalar AppGuard", true, "Conservar la configuración y los registros (para reinstalar más tarde)",
		func(keep bool) { a.startSelfUninstall(keep) })
}

// startSelfUninstall desinstala AppGuard por completo.
func (a *App) startSelfUninstall(keep bool) {
	if a.opts.Setup == nil {
		a.toast(toastInfo, "Modo demostración", "Aquí se desinstalaría AppGuard; en la demo no se toca nada.")
		return
	}
	w := newSetupWizard(a)
	w.uninstall, w.keepData, w.stage = true, keep, wizWorking
	a.wizard, a.installing = w, true
	a.pal.close()
	out := w.writer()
	a.async(func() func() {
		err := a.opts.Setup.Uninstall(keep, out)
		return func() {
			if err != nil {
				w.stage, w.err = wizFailed, err.Error()
				return
			}
			w.stage = wizDone
		}
	})
}

func (w *setupWizard) handle(gtx C) {
	a := w.a
	if w.installBtn.Clicked(gtx) && (w.stage == wizOptions || w.stage == wizFailed) && !w.uninstall {
		w.install()
	}
	if w.portableBtn.Clicked(gtx) && w.stage != wizWorking {
		if w.uninstall && w.stage == wizFailed {
			a.wizard, a.installing = nil, false
			return
		}
		a.installing = false
	}
	if w.openBtn.Clicked(gtx) && w.stage == wizDone && !w.uninstall {
		if a.opts.Setup != nil {
			if err := a.opts.Setup.LaunchInstalled(); err != nil {
				a.toast(toastError, "No se pudo abrir la copia instalada", err.Error())
				a.installing = false
				return
			}
			a.w.Perform(system.ActionClose)
			return
		}
		a.installing = false
	}
	if w.closeBtn.Clicked(gtx) && w.stage == wizDone {
		a.w.Perform(system.ActionClose)
	}
}

func (w *setupWizard) Layout(gtx C) D {
	w.handle(gtx)
	paint.Fill(gtx.Ops, colBg)
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(0.42, w.hero),
		layout.Rigid(func(gtx C) D { return vline(gtx, colBorder) }),
		layout.Flexed(0.58, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Center.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.UniformInset(32).Layout(gtx, func(gtx C) D {
					switch {
					case w.uninstall:
						return w.uninstallPane(gtx)
					case w.stage == wizOptions:
						return w.options(gtx)
					}
					return w.progress(gtx, "Instalando AppGuard", "AppGuard está instalado", "Ya puedes cerrar esta ventana o abrir la versión instalada.")
				})
			})
		}),
	)
}

func (w *setupWizard) hero(gtx C) D {
	a := w.a
	gtx.Constraints.Min = gtx.Constraints.Max
	paint.FillShape(gtx.Ops, colSurface, clipRect(gtx.Constraints.Max))
	// Halo suave detrás del logo.
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(logoW(112)),
			layout.Rigid(gap(22)),
			layout.Rigid(func(gtx C) D {
				return a.text(gtx, textStyle{size: sizeHero, color: colText, weight: font.SemiBold, lines: 1}, brand.Name)
			}),
			layout.Rigid(gap(6)),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(300))
				return a.text(gtx, textStyle{size: sizeBody, color: colMuted, align: text.Middle}, brand.Tagline+".")
			}),
			layout.Rigid(gap(28)),
			layout.Rigid(func(gtx C) D {
				feat := func(ic iconName, s string) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(iconW(ic, 15, colAccent)),
								layout.Rigid(spacer(10, 0)),
								layout.Rigid(a.label(s, sizeSmall, colMuted)),
							)
						})
					})
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					feat(icShield, "Vigila en segundo plano con 0 % de CPU en reposo"),
					feat(icTrash, "Desinstala sin dejar rastro"),
					feat(icBell, "Te avisa cuando actúa (si quieres)"),
					feat(icUnlock, "Todo es reversible desde la app"),
				)
			}),
		)
	})
}

func (w *setupWizard) options(gtx C) D {
	a := w.a
	opt := func(b *widget.Bool, title, sub string) layout.Widget {
		return func(gtx C) D {
			return a.settingRow(gtx, title, sub, func(gtx C) D { return a.toggle(gtx, b, false) })
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			title := "Instalar AppGuard"
			if a.setup.Installed {
				title = "Actualizar AppGuard"
			}
			return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.SemiBold, lines: 1}, title)
		}),
		layout.Rigid(gap(6)),
		layout.Rigid(func(gtx C) D {
			s := "Se copiará en Program Files, se registrará el servicio de vigilancia y aparecerá en «Aplicaciones instaladas» para poder desinstalarlo como cualquier otro programa."
			if a.setup.Installed {
				s = fmt.Sprintf("Ya tienes AppGuard %s instalado en %s. Se sustituirá por esta copia (%s) conservando tu configuración y tus bloqueos.",
					orDash(a.setup.Version), a.setup.Dir, strings.TrimPrefix(versionLabel(a.opts.Version), "AppGuard "))
			}
			return a.para(s, sizeBody, colMuted)(gtx)
		}),
		layout.Rigid(gap(22)),
		layout.Rigid(func(gtx C) D {
			return panel(gtx, colSurface, colBorderSoft, 8, 16, rowsWithLines(
				opt(&w.desktop, "Acceso directo en el escritorio", "Siempre se crea en el menú Inicio."),
				opt(&w.tray, "Icono en la bandeja al iniciar sesión", "Necesario para recibir avisos cuando AppGuard bloquee una app."),
			))
		}),
		layout.Rigid(gap(14)),
		layout.Rigid(func(gtx C) D {
			return a.callout(gtx, colInfo, icInfo, "", "Se instala para todos los usuarios del equipo. Puedes cambiar estas opciones después en Ajustes.")
		}),
		layout.Rigid(gap(24)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					label := "Instalar"
					if a.setup.Installed {
						label = "Actualizar"
					}
					return a.button(gtx, &w.installBtn, label, btnOpts{kind: btnPrimary, icon: icDownload})
				}),
				layout.Rigid(spacer(10, 0)),
				layout.Rigid(func(gtx C) D {
					label := "Usar sin instalar"
					if a.setup.Installed {
						label = "Ahora no"
					}
					return a.button(gtx, &w.portableBtn, label, btnOpts{kind: btnGhost})
				}),
			)
		}),
	)
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (w *setupWizard) uninstallPane(gtx C) D {
	body := "Se han quitado los bloqueos, el servicio, el icono de la bandeja y los accesos directos. La carpeta del programa se borrará al cerrar esta ventana."
	if w.keepData {
		body += " Tu configuración se ha conservado."
	}
	return w.progress(gtx, "Desinstalando AppGuard", "AppGuard se ha desinstalado", body)
}

func (w *setupWizard) progress(gtx C, working, done, doneBody string) D {
	a := w.a
	title := working
	switch w.stage {
	case wizDone:
		title = done
	case wizFailed:
		title = "Algo ha fallado"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					switch w.stage {
					case wizDone:
						return drawIcon(gtx, icCheck, 24, colSuccess)
					case wizFailed:
						return drawIcon(gtx, icAlert, 24, colError)
					}
					return a.spinner(gtx, 22, colAccent)
				}),
				layout.Rigid(spacer(12, 0)),
				layout.Flexed(1, func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeH1, color: colText, weight: font.SemiBold, lines: 1}, title)
				}),
			)
		}),
		layout.Rigid(gap(16)),
		layout.Rigid(func(gtx C) D {
			if w.stage != wizWorking {
				return D{}
			}
			return a.progressBar(gtx, 0, true)
		}),
		layout.Rigid(gap(12)),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = gtx.Dp(200), gtx.Dp(200)
			return layout.Background{}.Layout(gtx,
				func(gtx C) D { return frame(gtx, rgb(0x23272e), colBorderSoft, 8) },
				func(gtx C) D {
					gtx.Constraints.Min = gtx.Constraints.Max
					return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
						return material.List(a.th, &w.list).Layout(gtx, len(w.lines), func(gtx C, i int) D {
							l := w.lines[i]
							col := colMuted
							switch {
							case strings.Contains(l, "✓"):
								col = colSuccess
							case strings.Contains(l, "✗") || strings.Contains(strings.ToLower(l), "error"):
								col = colError
							}
							return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
								return a.text(gtx, textStyle{size: sizeSmall, color: col, mono: true}, l)
							})
						})
					})
				})
		}),
		layout.Rigid(gap(16)),
		layout.Rigid(func(gtx C) D {
			switch w.stage {
			case wizFailed:
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.callout(gtx, colError, icX, "", w.err) }),
					layout.Rigid(gap(14)),
					layout.Rigid(func(gtx C) D {
						if w.uninstall {
							return a.button(gtx, &w.portableBtn, "Volver", btnOpts{icon: icArrowL})
						}
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.button(gtx, &w.installBtn, "Reintentar", btnOpts{kind: btnPrimary, icon: icRefresh})
							}),
							layout.Rigid(spacer(10, 0)),
							layout.Rigid(func(gtx C) D { return a.button(gtx, &w.portableBtn, "Usar sin instalar", btnOpts{kind: btnGhost}) }),
						)
					}),
				)
			case wizDone:
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.callout(gtx, colSuccess, icCheck, "", doneBody) }),
					layout.Rigid(gap(14)),
					layout.Rigid(func(gtx C) D {
						if w.uninstall {
							return a.button(gtx, &w.closeBtn, "Cerrar", btnOpts{kind: btnPrimary})
						}
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.button(gtx, &w.openBtn, "Abrir AppGuard", btnOpts{kind: btnPrimary, icon: icExternal})
							}),
							layout.Rigid(spacer(10, 0)),
							layout.Rigid(func(gtx C) D { return a.button(gtx, &w.closeBtn, "Cerrar", btnOpts{kind: btnGhost}) }),
						)
					}),
				)
			}
			return D{}
		}),
	)
}

var _ = op.Ops{}
