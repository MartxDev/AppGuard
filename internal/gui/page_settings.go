package gui

import (
	"errors"
	"fmt"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"

	"appguard/internal/brand"
	"appguard/internal/config"
)

// settingsView reúne avisos, servicio, instalación y "acerca de".
type settingsView struct {
	a      *App
	list   widget.List
	loaded bool
	cfg    *config.Config

	nEnabled, nKills, nBlocked, nRemovals, nLowSpace widget.Bool
	tray                                             widget.Bool
	saving                                           bool

	svcInstall, svcStart, svcStop, svcRemove widget.Clickable
	svcBusy                                  string

	uninstallApp widget.Clickable
	testNotify   widget.Clickable

	restorePoint         widget.Bool
	exportBtn, importBtn widget.Clickable
	exporting            bool
	testing              bool
	upd                  updCard
}

func newSettings(a *App) *settingsView {
	v := &settingsView{a: a}
	v.list.Axis = layout.Vertical
	return v
}

func (v *settingsView) Title() string { return "Ajustes" }
func (v *settingsView) OnShow()       { v.load() }

func (v *settingsView) load() {
	a := v.a
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		return func() {
			v.loaded = true
			if err != nil {
				a.toast(toastError, "No se pudo leer la configuración", err.Error())
				return
			}
			v.cfg = cfg
			n := cfg.Notify()
			v.nEnabled.Value, v.nKills.Value, v.nBlocked.Value, v.nRemovals.Value = n.Enabled, n.Kills, n.BlockedLaunch, n.Removals
			v.nLowSpace.Value = n.WantsLowSpace()
			v.tray.Value = a.setup.TrayAtLogon
			v.restorePoint.Value = cfg.WantsRestorePoint()
		}
	})
}

// saveNotify guarda los ajustes de avisos (el agente los relee solo).
func (v *settingsView) saveNotify() {
	a := v.a
	low := v.nLowSpace.Value
	n := config.Notifications{Enabled: v.nEnabled.Value, Kills: v.nKills.Value, BlockedLaunch: v.nBlocked.Value, Removals: v.nRemovals.Value,
		LowSpace: &low}
	v.saving = true
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if err == nil {
			cfg.Notifications = &n
			err = a.b.SaveConfig(cfg)
		}
		return func() {
			v.saving = false
			if err != nil {
				a.toast(toastError, "No se pudieron guardar los avisos", err.Error())
				v.load()
				return
			}
			a.notify = n
			if n.Enabled {
				a.toast(toastSuccess, "Avisos actualizados", "")
			} else {
				a.toast(toastInfo, "Avisos desactivados", "AppGuard seguirá actuando, pero sin avisarte.")
			}
		}
	})
}

func (v *settingsView) setTray(on bool) {
	a := v.a
	if a.opts.Setup == nil {
		a.setup.TrayAtLogon = on
		return
	}
	a.async(func() func() {
		err := a.opts.Setup.SetTrayAtLogon(on)
		return func() {
			if err != nil {
				a.toast(toastError, "No se pudo cambiar el inicio automático", err.Error())
				v.tray.Value = !on
				return
			}
			a.setup.TrayAtLogon = on
		}
	})
}

func (v *settingsView) service(action, done string) {
	a := v.a
	v.svcBusy = action
	a.async(func() func() {
		out, err := a.b.ServiceAction(action)
		return func() {
			v.svcBusy = ""
			if err != nil {
				a.toast(toastError, "No se pudo completar la acción", err.Error())
			} else {
				a.toast(toastSuccess, done, firstLine(strings.TrimSpace(out)))
			}
			a.refreshGlobal()
		}
	})
}

func (v *settingsView) handle(gtx C) {
	a := v.a
	changed := false
	for _, b := range []*widget.Bool{&v.nEnabled, &v.nKills, &v.nBlocked, &v.nRemovals, &v.nLowSpace} {
		if b.Update(gtx) {
			changed = true
		}
	}
	if changed {
		v.saveNotify()
	}
	if v.tray.Update(gtx) {
		v.setTray(v.tray.Value)
	}
	if v.testNotify.Clicked(gtx) && !v.testing {
		if a.opts.Setup == nil {
			a.toast(toastWarn, "Así se verán los avisos", "Ejemplo: se finalizaron 2 procesos de una app vigilada.")
		} else {
			v.testing = true
			a.async(func() func() {
				err := a.opts.Setup.TestNotification()
				return func() {
					v.testing = false
					if err != nil {
						a.toast(toastError, "El aviso no se ha mostrado", err.Error())
					} else {
						a.toast(toastSuccess, "Windows ha mostrado el aviso", "Los avisos de la bandeja funcionan en este equipo.")
					}
				}
			})
		}
	}
	if v.svcBusy == "" {
		if v.svcInstall.Clicked(gtx) {
			v.service("install", "Servicio instalado e iniciado")
		}
		if v.svcStart.Clicked(gtx) {
			v.service("start", "Servicio iniciado")
		}
		if v.svcStop.Clicked(gtx) {
			a.confirm("¿Detener la vigilancia?", "Las apps configuradas no se vigilarán hasta que vuelvas a iniciar el servicio o reinicies el equipo.",
				"Detener", true, "", func(bool) { v.service("stop", "Servicio detenido") })
		}
		if v.svcRemove.Clicked(gtx) {
			a.confirm("¿Quitar el servicio?", "Se mantienen la configuración y los bloqueos (IFEO y carpetas), pero nada se vigilará en segundo plano.",
				"Quitar servicio", true, "", func(bool) { v.service("uninstall", "Servicio quitado") })
		}
	}
	if v.uninstallApp.Clicked(gtx) {
		a.askSelfUninstall()
	}
	if v.restorePoint.Update(gtx) {
		v.saveRestorePoint(v.restorePoint.Value)
	}
	if !v.exporting && v.exportBtn.Clicked(gtx) {
		v.exportConfig()
	}
	if !v.exporting && v.importBtn.Clicked(gtx) {
		v.importConfig()
	}
	v.handleUpdates(gtx)
}

func (v *settingsView) Layout(gtx C) D {
	a := v.a
	if !v.loaded {
		v.loaded = true
		v.load()
	}
	v.handle(gtx)
	return a.scrollPage(gtx, &v.list,
		a.header("Ajustes", "Avisos, servicio de vigilancia, actualizaciones e instalación."),
		a.sectionTitle("Avisos"),
		v.notifyCard,
		gap(24),
		a.sectionTitle("Servicio de vigilancia"),
		v.serviceCard,
		gap(24),
		a.sectionTitle("Seguridad y copias"),
		v.safetyCard,
		gap(24),
		a.sectionTitle("Funcionamiento"),
		v.tuningCard,
		gap(24),
		a.sectionTitle("Actualizaciones"),
		v.updatesCard,
		gap(24),
		a.sectionTitle("Instalación"),
		v.installCard,
		gap(24),
		v.about,
	)
}

// settingRow es una fila de ajuste con título, descripción y control.
func (a *App) settingRow(gtx C, title, sub string, control layout.Widget) D {
	return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(a.label(title, sizeBody, colText)),
					layout.Rigid(func(gtx C) D {
						if sub == "" {
							return D{}
						}
						return layout.Inset{Top: 2}.Layout(gtx, a.para(sub, sizeSmall, colPlaceholder))
					}),
				)
			}),
			layout.Rigid(spacer(20, 0)),
			layout.Rigid(control),
		)
	})
}

func rowsWithLines(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		var cs []layout.FlexChild
		for i, w := range ws {
			if i > 0 {
				cs = append(cs, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
			}
			cs = append(cs, layout.Rigid(w))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, cs...)
	}
}

func (v *settingsView) notifyCard(gtx C) D {
	a := v.a
	off := !v.nEnabled.Value
	sub := func(b *widget.Bool, title, desc string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: 18}.Layout(gtx, func(gtx C) D {
				return a.settingRow(gtx, title, desc, func(gtx C) D { return a.toggle(gtx, b, off || v.saving) })
			})
		}
	}
	return panel(gtx, colSurface, colBorder, 12, 16, rowsWithLines(
		func(gtx C) D {
			return a.settingRow(gtx, "Avisarme cuando AppGuard bloquee una app",
				"Notificaciones de Windows cuando el servicio actúa. AppGuard sigue protegiendo aunque las desactives.",
				func(gtx C) D { return a.toggle(gtx, &v.nEnabled, v.saving) })
		},
		sub(&v.nKills, "Al finalizar procesos", "Una app vigilada se ha abierto y se ha cerrado al instante."),
		sub(&v.nBlocked, "Al impedir que se abra", "Se intentó abrir un ejecutable bloqueado por nombre."),
		sub(&v.nRemovals, "Al eliminar una reinstalación", "La app volvió a instalarse (o quedaron restos) y se ha eliminado."),
		sub(&v.nLowSpace, "Poco espacio en disco", "A un disco le queda poco espacio libre (como mucho un aviso al día por disco). Al pulsarlo se abre Liberar espacio."),
		func(gtx C) D {
			return a.settingRow(gtx, "Icono en la bandeja al iniciar sesión",
				"Es quien muestra los avisos en el escritorio. Sin él, solo verás los avisos con esta ventana abierta.",
				func(gtx C) D { return a.toggle(gtx, &v.tray, a.opts.Setup == nil && !a.b.IsDemo()) })
		},
		func(gtx C) D {
			desc := "Envía un aviso de prueba de Windows, igual que los de la bandeja, y comprueba que se muestra."
			if a.opts.Setup == nil {
				desc = "Muestra un aviso de ejemplo en esta ventana."
			}
			return a.settingRow(gtx, "Probar", desc,
				func(gtx C) D {
					if v.testing {
						return a.spinner(gtx, 18, colAccent)
					}
					return a.button(gtx, &v.testNotify, "Enviar aviso de prueba", btnOpts{icon: icBell, small: true})
				})
		},
	))
}

func (v *settingsView) serviceCard(gtx C) D {
	a := v.a
	installed := a.svc != "no instalado"
	running := a.svc == "en ejecución"
	busy := v.svcBusy != ""
	return panel(gtx, colSurface, colBorder, 12, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return dot(gtx, svcColor(a.svc).c(), 9) }),
					layout.Rigid(spacer(10, 0)),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(a.bold("Servicio "+a.svc, sizeBody, colText)),
							layout.Rigid(a.para("Se ejecuta como servicio de Windows (LocalSystem), arranca con el equipo y se reinicia solo si falla. En reposo consume 0 % de CPU.", sizeSmall, colPlaceholder)),
						)
					}),
					layout.Rigid(func(gtx C) D {
						if busy {
							return a.spinner(gtx, 18, colAccent)
						}
						return D{}
					}),
				)
			}),
			layout.Rigid(gap(14)),
			layout.Rigid(func(gtx C) D {
				label := "Instalar e iniciar"
				if installed {
					label = "Reinstalar / actualizar"
				}
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						kind := btnSecondary
						if !installed {
							kind = btnPrimary
						}
						return a.button(gtx, &v.svcInstall, label, btnOpts{kind: kind, icon: icDownload, disabled: busy})
					}),
					layout.Rigid(spacer(8, 0)),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &v.svcStart, "Iniciar", btnOpts{icon: icPlay, disabled: busy || !installed || running})
					}),
					layout.Rigid(spacer(8, 0)),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &v.svcStop, "Detener", btnOpts{icon: icPause, disabled: busy || !running})
					}),
					layout.Flexed(1, fill),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &v.svcRemove, "Quitar servicio", btnOpts{kind: btnGhost, disabled: busy || !installed})
					}),
				)
			}),
		)
	})
}

func (v *settingsView) saveRestorePoint(on bool) {
	a := v.a
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if err == nil {
			cfg.RestorePoint = &on
			err = a.b.SaveConfig(cfg)
		}
		return func() {
			if err != nil {
				a.toast(toastError, "No se pudo guardar el ajuste", err.Error())
				v.restorePoint.Value = !on
			}
		}
	})
}

// exportConfig guarda las apps vigiladas y los ajustes en un archivo .json.
func (v *settingsView) exportConfig() {
	a := v.a
	v.exporting = true
	a.async(func() func() {
		path, err := fileDialog(a.hwnd, true, "Exportar la configuración de AppGuard", "appguard-config.json")
		if err == nil {
			err = a.b.ExportConfig(path)
		}
		return func() {
			v.exporting = false
			switch {
			case errors.Is(err, errCancelled):
			case err != nil:
				a.toast(toastError, "No se pudo exportar", err.Error())
			default:
				a.toast(toastSuccess, "Configuración exportada", path)
			}
		}
	})
}

// importConfig añade las apps vigiladas de un archivo exportado.
func (v *settingsView) importConfig() {
	a := v.a
	v.exporting = true
	a.async(func() func() {
		path, err := fileDialog(a.hwnd, false, "Importar apps vigiladas", "")
		var added, replaced int
		var skipped []string
		if err == nil {
			added, replaced, skipped, err = a.b.ImportConfig(path)
		}
		return func() {
			v.exporting = false
			switch {
			case errors.Is(err, errCancelled):
				return
			case err != nil:
				a.toast(toastError, "No se pudo importar", err.Error())
				return
			}
			msg := fmt.Sprintf("%d nuevas, %d actualizadas.", added, replaced)
			if len(skipped) > 0 {
				msg += fmt.Sprintf(" %d descartadas por no ser seguras: %s", len(skipped), strings.Join(skipped, "; "))
				a.toast(toastWarn, "Importación con avisos", msg)
			} else {
				a.toast(toastSuccess, "Apps vigiladas importadas", msg+" Pulsa Aplicar en cada una para desinstalarlas ya; el servicio ya las vigila.")
			}
			a.refreshGlobal()
			v.load()
		}
	})
}

func (v *settingsView) safetyCard(gtx C) D {
	a := v.a
	busy := v.exporting
	return panel(gtx, colSurface, colBorder, 12, 16, rowsWithLines(
		func(gtx C) D {
			return a.settingRow(gtx, "Punto de restauración antes de desinstalar",
				"Antes de desinstalar a fondo desde AppGuard, crea un punto de restauración de Windows (si la Protección del sistema está activada; Windows permite uno cada 24 horas).",
				func(gtx C) D { return a.toggle(gtx, &v.restorePoint, !v.loaded) })
		},
		func(gtx C) D {
			return a.settingRow(gtx, "Copias del registro",
				"Todo lo que se borra del registro se guarda antes en una copia .reg. Puedes restaurarlas en Actividad → Copias del registro.",
				func(gtx C) D { return D{} })
		},
		func(gtx C) D {
			return a.settingRow(gtx, "Llevar la configuración a otro equipo",
				"Exporta las apps vigiladas y los ajustes a un archivo .json, o importa las de otro equipo (se revisan con las mismas salvaguardas).",
				func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.button(gtx, &v.exportBtn, "Exportar…", btnOpts{icon: icUpload, small: true, disabled: busy})
						}),
						layout.Rigid(spacer(8, 0)),
						layout.Rigid(func(gtx C) D {
							return a.button(gtx, &v.importBtn, "Importar…", btnOpts{icon: icDownload, small: true, disabled: busy})
						}),
					)
				})
		},
	))
}

func (v *settingsView) tuningCard(gtx C) D {
	a := v.a
	c := v.cfg
	if c == nil {
		c = config.Default()
	}
	kv := func(k, val string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, a.label(k, sizeBody, colMuted)),
					layout.Rigid(a.mono(val, colText, 1)),
				)
			})
		}
	}
	secs := func(ms int) string { return strings.Replace(fmt.Sprintf("%.1f s", float64(ms)/1000), ".", ",", 1) }
	return panel(gtx, colSurface, colBorder, 12, 16, rowsWithLines(
		kv("Procesos nuevos", "al instante (avisos del kernel, ETW)"),
		kv("Respaldo del sondeo", "cada 30 s"),
		kv("Si ETW no está disponible", "cada "+secs(c.PollIntervalMs)+fmt.Sprintf("; %d ms tras detectar", c.AggressiveIntervalMs)),
		kv("Comprobación completa", fmt.Sprintf("cada %d min", c.FullCheckMinutes)),
		kv("Registro, programas, servicios, tareas, carpetas", "por eventos (0 % CPU)"),
	))
}

func (v *settingsView) installCard(gtx C) D {
	a := v.a
	s := a.setup
	ver := s.Version
	if ver == "" {
		ver = a.opts.Version
	}
	where := s.Dir
	if !s.Installed {
		where = "No instalado (se está ejecutando como portable)"
	}
	return panel(gtx, colSurface, colBorder, 12, 16, rowsWithLines(
		func(gtx C) D {
			return a.settingRow(gtx, "Versión instalada", ver, func(gtx C) D { return D{} })
		},
		func(gtx C) D {
			return a.settingRow(gtx, "Ubicación", where, func(gtx C) D { return D{} })
		},
		func(gtx C) D {
			return a.settingRow(gtx, "Desinstalar AppGuard",
				"Quita los bloqueos, el servicio, el icono de la bandeja, los accesos directos y el programa.",
				func(gtx C) D {
					return a.button(gtx, &v.uninstallApp, "Desinstalar…", btnOpts{kind: btnDanger, icon: icTrash, disabled: !s.Installed && a.opts.Setup != nil})
				})
		},
	))
}

func (v *settingsView) about(gtx C) D {
	a := v.a
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(logoW(36)),
		layout.Rigid(spacer(12, 0)),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.SemiBold, lines: 1}, versionLabel(a.opts.Version))
				}),
				layout.Rigid(a.label(brand.Tagline+". Interfaz nativa con aceleración por GPU.", sizeSmall, colPlaceholder)),
			)
		}),
	)
}
