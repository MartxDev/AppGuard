package gui

import (
	"image"
	"image/color"
	"time"

	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

var color0 color.NRGBA // transparente

func opInvalidateAt(t time.Time) op.InvalidateCmd { return op.InvalidateCmd{At: t} }

// paintBg rellena todo el área disponible.
func paintBg(gtx C, col color.NRGBA) {
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

func clipRect(sz image.Point) clip.Op { return clip.Rect{Max: sz}.Op() }

// busy lo implementan las vistas que no deben abandonarse mientras trabajan.
type busy interface{ Busy() bool }

// commands son las acciones de la paleta (Ctrl+K).
func (a *App) commands() []*command {
	nav := func(id string) func() { return func() { a.goRoot(id) } }
	svc := func(action, done string) func() {
		return func() {
			a.async(func() func() {
				out, err := a.b.ServiceAction(action)
				return func() {
					if err != nil {
						a.toast(toastError, "No se pudo completar la acción", err.Error())
					} else {
						a.toast(toastSuccess, done, firstLine(out))
					}
					a.refreshGlobal()
				}
			})
		}
	}
	setNotify := func(on bool) func() {
		return func() {
			a.async(func() func() {
				cfg, err := a.b.LoadConfig()
				if err == nil {
					n := cfg.Notify()
					n.Enabled = on
					cfg.Notifications = &n
					err = a.b.SaveConfig(cfg)
				}
				return func() {
					if err != nil {
						a.toast(toastError, "No se pudo guardar", err.Error())
						return
					}
					a.notify.Enabled = on
					if sv, ok := a.sections[a.sectionIndex("settings")].stack[0].(*settingsView); ok {
						sv.load()
					}
					if on {
						a.toast(toastSuccess, "Avisos activados", "")
					} else {
						a.toast(toastInfo, "Avisos desactivados", "AppGuard seguirá actuando, pero sin avisarte.")
					}
				}
			})
		}
	}
	cs := []*command{
		{title: "Inicio", hint: "Ctrl+1", icon: icHome, run: nav("home")},
		{title: "Apps vigiladas", hint: "Ctrl+2", icon: icShield, run: nav("targets")},
		{title: "Bloquear una app", hint: "Ctrl+3", icon: icBan, run: nav("block")},
		{title: "Desinstalar un programa sin dejar rastro", hint: "Ctrl+4", icon: icTrash, run: nav("uninstall")},
		{title: "Liberar espacio en disco", hint: "Ctrl+5", icon: icDrive, run: nav("space")},
		{title: "Ver actividad", hint: "Ctrl+6", icon: icActivity, run: nav("activity")},
		{title: "Ajustes", hint: "Ctrl+,", icon: icSliders, run: nav("settings")},
	}
	if a.notify.Enabled {
		cs = append(cs, &command{title: "Desactivar avisos", hint: "Ajustes", icon: icBellOff, run: setNotify(false)})
	} else {
		cs = append(cs, &command{title: "Activar avisos", hint: "Ajustes", icon: icBell, run: setNotify(true)})
	}
	switch a.svc {
	case "no instalado":
		cs = append(cs, &command{title: "Instalar el servicio de vigilancia", hint: "Servicio", icon: icDownload, run: svc("install", "Servicio instalado")})
	case "en ejecución":
		cs = append(cs, &command{title: "Detener el servicio", hint: "Servicio", icon: icPause, run: func() {
			a.confirm("¿Detener la vigilancia?", "Las apps configuradas no se vigilarán hasta que vuelvas a iniciar el servicio.",
				"Detener", true, "", func(bool) { svc("stop", "Servicio detenido")() })
		}})
	default:
		cs = append(cs, &command{title: "Iniciar el servicio", hint: "Servicio", icon: icPlay, run: svc("start", "Servicio iniciado")})
	}
	if a.upd != nil {
		if a.updateAvailable() {
			cs = append(cs, &command{title: "Instalar AppGuard " + a.updS.st.Latest, hint: "Actualizaciones", icon: icDownload, run: func() {
				a.goRoot("settings")
				a.push(newUpdateView(a))
			}})
		}
		cs = append(cs, &command{title: "Buscar actualizaciones", hint: "Actualizaciones", icon: icDownload, run: func() { a.checkUpdates(true) }})
	}
	cs = append(cs, &command{title: "Actualizar estado", hint: "", icon: icRefresh, run: func() {
		a.refreshGlobal()
		a.showTop()
	}})
	// Acceso directo a cada app vigilada.
	if cfg, err := a.b.LoadConfig(); err == nil {
		for _, t := range cfg.Targets {
			if !t.Action.Watches() {
				continue
			}
			id := t.ID
			cs = append(cs, &command{title: t.DisplayName, hint: "App vigilada", icon: icShield, run: func() {
				a.goRoot("targets")
				if tv, ok := a.section().top().(*targetsView); ok {
					tv.sel = id
				}
			}})
		}
	}
	return cs
}

// fill ocupa todo el espacio flexible (empuja lo siguiente al extremo).
func fill(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)} }
