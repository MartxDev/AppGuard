package gui

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"appguard/internal/config"
	"appguard/internal/inventory"
	"appguard/internal/update"
)

// Updater busca e instala versiones nuevas desde GitHub Releases.
type Updater interface {
	Repo() string
	// Status es lo último que se sabe (update.json), sin consultar la red.
	Status() update.Status
	Check(prerelease bool) (update.Status, error)
	// Install descarga, verifica e instala la última versión. out recibe el
	// registro del instalador.
	Install(prerelease bool, progress func(done, total int64), out io.Writer) error
}

// updState es lo que la interfaz sabe de las actualizaciones.
type updState struct {
	st       update.Status
	checking bool
	prefs    config.Updates
	// skipped: versión que se ha descartado del aviso de Inicio.
	skipped string
	loaded  bool
}

// loadUpdates lee el estado y, si hace mucho que nadie comprueba (por
// ejemplo, sin el servicio instalado), comprueba en segundo plano.
func (a *App) loadUpdates() {
	if a.upd == nil {
		return
	}
	a.async(func() func() {
		st := a.upd.Status()
		prefs := config.DefaultUpdates()
		if cfg, err := a.b.LoadConfig(); err == nil {
			prefs = cfg.UpdatePrefs()
		}
		return func() {
			a.updS.st, a.updS.prefs, a.updS.loaded = st, prefs, true
			if prefs.AutoCheck && time.Since(st.Checked) > 12*time.Hour {
				a.checkUpdates(false)
			}
		}
	})
}

// checkUpdates consulta GitHub. Con loud avisa también si no hay nada.
func (a *App) checkUpdates(loud bool) {
	if a.upd == nil || a.updS.checking {
		return
	}
	a.updS.checking = true
	pre := a.updS.prefs.Prerelease
	a.async(func() func() {
		st, err := a.upd.Check(pre)
		return func() {
			a.updS.checking = false
			a.updS.st = st
			switch {
			case err != nil && errors.Is(err, update.ErrNoRelease):
				if loud {
					a.toast(toastInfo, "No hay versiones publicadas", "Todavía no hay ninguna versión en github.com/"+a.upd.Repo()+".")
				}
			case err != nil:
				if loud {
					a.toast(toastError, "No se pudo comprobar", err.Error())
				}
			case st.Available:
				a.toast(toastInfo, "Versión "+st.Latest+" disponible", "Puedes instalarla desde Ajustes → Actualizaciones.")
			case loud:
				a.toast(toastSuccess, "AppGuard está al día", "La última versión publicada es la "+orDash(st.Latest)+".")
			}
		}
	})
}

// updateAvailable indica si hay una versión nueva que ofrecer.
func (a *App) updateAvailable() bool {
	return a.upd != nil && a.updS.st.Available && a.updS.st.Latest != "" && update.Newer(a.updS.st.Latest, a.opts.Version)
}

// ---------------------------------------------------------------------------
// Tarjeta de Ajustes

type updCard struct {
	check, install, notes, retry widget.Clickable
	auto, autoInstall, pre       widget.Bool
	loaded, saving               bool
}

func (v *settingsView) handleUpdates(gtx C) {
	a := v.a
	u := &v.upd
	if !u.loaded && a.updS.loaded {
		u.loaded = true
		p := a.updS.prefs
		u.auto.Value, u.autoInstall.Value, u.pre.Value = p.AutoCheck, p.AutoInstall, p.Prerelease
	}
	if u.check.Clicked(gtx) || u.retry.Clicked(gtx) {
		a.checkUpdates(true)
	}
	if u.install.Clicked(gtx) && a.updateAvailable() {
		a.push(newUpdateView(a))
	}
	if u.notes.Clicked(gtx) {
		url := a.updS.st.URL
		if url == "" && a.upd != nil {
			url = "https://github.com/" + a.upd.Repo() + "/releases"
		}
		if err := openURL(url); err != nil {
			a.toast(toastError, "No se pudo abrir el navegador", err.Error())
		}
	}
	changed := false
	for _, b := range []*widget.Bool{&u.auto, &u.autoInstall, &u.pre} {
		if b.Update(gtx) {
			changed = true
		}
	}
	if changed {
		v.saveUpdates()
	}
}

func (v *settingsView) saveUpdates() {
	a := v.a
	u := &v.upd
	p := config.Updates{AutoCheck: u.auto.Value, AutoInstall: u.auto.Value && u.autoInstall.Value, Prerelease: u.pre.Value}
	u.saving = true
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if err == nil {
			cfg.Updates = &p
			err = a.b.SaveConfig(cfg)
		}
		return func() {
			u.saving = false
			if err != nil {
				a.toast(toastError, "No se pudieron guardar los ajustes", err.Error())
				u.auto.Value, u.autoInstall.Value, u.pre.Value = a.updS.prefs.AutoCheck, a.updS.prefs.AutoInstall, a.updS.prefs.Prerelease
				return
			}
			prev := a.updS.prefs
			a.updS.prefs = p
			if p.Prerelease != prev.Prerelease {
				a.checkUpdates(false) // cambia qué versiones cuentan
			}
		}
	})
}

func (v *settingsView) updatesCard(gtx C) D {
	a := v.a
	u := &v.upd
	s := a.updS
	repo := "GitHub"
	if a.upd != nil {
		repo = "github.com/" + a.upd.Repo()
	}
	status := func(gtx C) D {
		title, sub := "AppGuard está al día", fmt.Sprintf("Versión %s · comprobado %s", versionNumber(a.opts.Version), ago(s.st.Checked))
		var control layout.Widget
		switch {
		case a.upd == nil:
			title, sub = "Actualizaciones no disponibles", "Esta copia no puede actualizarse sola."
			control = func(gtx C) D { return D{} }
		case s.checking:
			title, sub = "Buscando actualizaciones…", "Consultando "+repo+"."
			control = func(gtx C) D { return a.spinner(gtx, 18, colAccent) }
		case a.updateAvailable():
			title = "Versión " + s.st.Latest + " disponible"
			sub = fmt.Sprintf("Tienes la %s.", versionNumber(a.opts.Version))
			if n := update.FirstLines(s.st.Notes, 3); n != "" {
				sub += " " + strings.ReplaceAll(n, "\n", " · ")
			}
			control = func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &u.notes, "Novedades", btnOpts{icon: icExternal, small: true})
					}),
					layout.Rigid(spacer(8, 0)),
					layout.Rigid(func(gtx C) D {
						return a.button(gtx, &u.install, "Actualizar ahora", btnOpts{kind: btnPrimary, icon: icDownload, small: true})
					}),
				)
			}
		case s.st.Error != "" && !strings.Contains(s.st.Error, "no hay ninguna versión"):
			title, sub = "No se pudo comprobar", s.st.Error
			control = func(gtx C) D { return a.button(gtx, &u.retry, "Reintentar", btnOpts{icon: icRefresh, small: true}) }
		case s.st.Error != "":
			title = "Sin versiones publicadas"
			sub = "Todavía no hay versiones en " + repo + ". Tienes la " + versionNumber(a.opts.Version) + "."
		}
		if control == nil {
			control = func(gtx C) D {
				return a.button(gtx, &u.check, "Buscar actualizaciones", btnOpts{icon: icRefresh, small: true})
			}
		}
		return a.settingRow(gtx, title, sub, control)
	}
	off := a.upd == nil || u.saving
	return panel(gtx, colSurface, colBorder, 12, 16, rowsWithLines(
		status,
		func(gtx C) D {
			return a.settingRow(gtx, "Buscar actualizaciones automáticamente",
				"El servicio consulta "+repo+" al arrancar y cada 6 horas.",
				func(gtx C) D { return a.toggle(gtx, &u.auto, off) })
		},
		func(gtx C) D {
			return layout.Inset{Left: 18}.Layout(gtx, func(gtx C) D {
				return a.settingRow(gtx, "Instalarlas sin preguntar",
					"Se descargan, se comprueba su SHA-256 (y su firma) y se instalan solas. Si algo falla, se mantiene la versión actual. Si lo desactivas, solo te avisa.",
					func(gtx C) D { return a.toggle(gtx, &u.autoInstall, off || !u.auto.Value) })
			})
		},
		func(gtx C) D {
			return a.settingRow(gtx, "Incluir versiones preliminares",
				"También las marcadas como «pre-release» en GitHub (pueden tener fallos).",
				func(gtx C) D { return a.toggle(gtx, &u.pre, off) })
		},
	))
}

// versionNumber quita la "v" inicial para mostrarla.
func versionNumber(v string) string {
	if pv, ok := update.ParseVersion(v); ok && pv.Ahead == 0 && !pv.Dirty {
		return pv.String()
	}
	if v == "" {
		return "dev"
	}
	return strings.TrimPrefix(v, "v")
}

// ---------------------------------------------------------------------------
// Aviso en Inicio

type updBanner struct{ install, later widget.Clickable }

func (a *App) updateBanner(gtx C, b *updBanner) D {
	if !a.updateAvailable() || a.updS.skipped == a.updS.st.Latest {
		return D{}
	}
	if b.install.Clicked(gtx) {
		a.goPage("settings")
		a.push(newUpdateView(a))
	}
	if b.later.Clicked(gtx) {
		a.updS.skipped = a.updS.st.Latest
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		return panel(gtx, colSurface, colBorder, 12, 12, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(iconTile(icDownload, colAccent, 34, 17)),
				layout.Rigid(spacer(14, 0)),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.text(gtx, textStyle{size: sizeBody, color: colText, weight: font.SemiBold, lines: 1},
								"AppGuard "+a.updS.st.Latest+" está disponible")
						}),
						layout.Rigid(a.label("Tienes la "+versionNumber(a.opts.Version)+". La actualización conserva tu configuración y tus bloqueos.", sizeSmall, colMuted)),
					)
				}),
				layout.Rigid(spacer(12, 0)),
				layout.Rigid(func(gtx C) D { return a.button(gtx, &b.later, "Más tarde", btnOpts{kind: btnGhost, small: true}) }),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(func(gtx C) D {
					return a.button(gtx, &b.install, "Actualizar", btnOpts{kind: btnPrimary, icon: icDownload, small: true})
				}),
			)
		})
	})
}

// ---------------------------------------------------------------------------
// Pantalla de actualización

type updStage int

const (
	updDownloading updStage = iota
	updInstalling
	updDone
	updFailed
)

type updateView struct {
	a           *App
	stage       updStage
	from, to    string
	done, total int64
	lines       []string
	err         string
	list        widget.List
	page        widget.List
	retry, back widget.Clickable
	restartAt   time.Time
}

func newUpdateView(a *App) *updateView {
	v := &updateView{a: a, from: versionNumber(a.opts.Version), to: a.updS.st.Latest}
	v.list.Axis, v.page.Axis = layout.Vertical, layout.Vertical
	v.list.ScrollToEnd = true
	v.start()
	return v
}

func (v *updateView) Title() string { return "Actualizar" }
func (v *updateView) Busy() bool    { return v.stage == updDownloading || v.stage == updInstalling }

// Finished: tras instalar no tiene sentido volver a esta pantalla.
func (v *updateView) Finished() bool { return v.stage == updDone }

func (v *updateView) start() {
	a := v.a
	v.stage, v.err, v.lines, v.done, v.total = updDownloading, "", nil, 0, 0
	pre := a.updS.prefs.Prerelease
	w := &lineWriter{emit: func(l string) {
		a.post(func() {
			if v.stage == updDownloading {
				v.stage = updInstalling
			}
			v.lines = append(v.lines, l)
		})
	}}
	a.async(func() func() {
		last := time.Time{}
		err := a.upd.Install(pre, func(done, total int64) {
			if time.Since(last) < 80*time.Millisecond && done != total {
				return
			}
			last = time.Now()
			a.post(func() { v.done, v.total = done, total })
		}, w)
		return func() {
			if err != nil {
				v.stage, v.err = updFailed, err.Error()
				a.toast(toastError, "No se pudo actualizar", err.Error())
				return
			}
			v.stage = updDone
			a.updS.st.Available = false
			a.toast(toastSuccess, "AppGuard "+v.to+" instalado", "")
			if a.opts.Setup != nil {
				// La copia instalada es ya la nueva: se abre y esta se cierra.
				v.restartAt = time.Now().Add(1500 * time.Millisecond)
			}
		}
	})
}

func (v *updateView) Layout(gtx C) D {
	a := v.a
	if v.retry.Clicked(gtx) && v.stage == updFailed {
		v.start()
	}
	if v.back.Clicked(gtx) && !v.Busy() {
		a.goRoot("settings")
	}
	if !v.restartAt.IsZero() {
		if time.Now().Before(v.restartAt) {
			gtx.Execute(opInvalidateAt(v.restartAt))
		} else {
			v.restartAt = time.Time{}
			if err := a.opts.Setup.LaunchInstalled(); err != nil {
				a.toast(toastWarn, "Abre AppGuard de nuevo", "La versión nueva está instalada, pero no se pudo abrir sola: "+err.Error())
			} else {
				a.closeWindow()
			}
		}
	}
	title, sub := "Actualizando a la versión "+v.to, "De la "+v.from+" a la "+v.to+". Tu configuración y tus bloqueos se conservan."
	switch v.stage {
	case updDone:
		title = "AppGuard " + v.to + " instalado"
		if a.opts.Setup != nil {
			sub = "Abriendo la versión nueva…"
		} else {
			sub = "La actualización ha terminado."
		}
	case updFailed:
		title, sub = "No se pudo actualizar", "Sigues con la versión "+v.from+": no se ha cambiado nada que no se pueda repetir."
	}
	return a.scrollPage(gtx, &v.page,
		a.header(title, sub),
		func(gtx C) D { return v.progress(gtx) },
		gap(14),
		func(gtx C) D { return v.log(gtx) },
		gap(16),
		func(gtx C) D { return v.actions(gtx) },
	)
}

func (v *updateView) progress(gtx C) D {
	a := v.a
	var frac float32
	indet := true
	label := "Conectando con GitHub…"
	switch v.stage {
	case updDownloading:
		if v.total > 0 {
			frac, indet = float32(v.done)/float32(v.total), false
			label = fmt.Sprintf("Descargando %s de %s", inventory.HumanSize(v.done), inventory.HumanSize(v.total))
		} else if v.done > 0 {
			label = "Descargando " + inventory.HumanSize(v.done)
		}
	case updInstalling:
		label = "Verificada. Instalando…"
	case updDone:
		frac, indet, label = 1, false, "Hecho"
	case updFailed:
		return a.callout(gtx, colError, icAlert, "", v.err)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if v.stage == updDone {
						return drawIcon(gtx, icCheck, 16, colSuccess)
					}
					return a.spinner(gtx, 14, colAccent)
				}),
				layout.Rigid(spacer(8, 0)),
				layout.Rigid(a.label(label, sizeSmall, colMuted)),
			)
		}),
		layout.Rigid(gap(10)),
		layout.Rigid(func(gtx C) D { return a.progressBar(gtx, frac, indet) }),
	)
}

func (v *updateView) log(gtx C) D {
	a := v.a
	if len(v.lines) == 0 {
		return D{}
	}
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = gtx.Dp(220), gtx.Dp(220)
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { return frame(gtx, colLog, colBorder, 12) },
		func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
				return material.List(a.th, &v.list).Layout(gtx, len(v.lines), func(gtx C, i int) D {
					l := v.lines[i]
					col := colMuted
					if strings.Contains(strings.ToLower(l), "error") || strings.HasPrefix(l, "Aviso") {
						col = colWarning
					}
					return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
						return a.text(gtx, textStyle{size: sizeSmall, color: col, mono: true}, l)
					})
				})
			})
		})
}

func (v *updateView) actions(gtx C) D {
	a := v.a
	switch v.stage {
	case updFailed:
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.retry, "Reintentar", btnOpts{kind: btnPrimary, icon: icRefresh})
			}),
			layout.Rigid(spacer(10, 0)),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.back, "Volver a Ajustes", btnOpts{kind: btnGhost, icon: icArrowL})
			}),
		)
	case updDone:
		if a.opts.Setup != nil {
			return D{}
		}
		return a.button(gtx, &v.back, "Volver a Ajustes", btnOpts{kind: btnGhost, icon: icArrowL})
	}
	return D{}
}

// ---------------------------------------------------------------------------
// Demostración

// demoUpdater simula GitHub: siempre hay una versión un poco más nueva.
type demoUpdater struct {
	cur string
	st  update.Status
}

func newDemoUpdater(cur string) *demoUpdater {
	next := "1.1.0"
	if v, ok := update.ParseVersion(cur); ok {
		next = fmt.Sprintf("%d.%d.0", v.Major, v.Minor+1)
	}
	return &demoUpdater{cur: cur, st: update.Status{
		Checked: time.Now().Add(-40 * time.Minute), Latest: next, Available: true,
		Notes: "- Tamaño de cada programa al desinstalar\n- Actualizaciones automáticas desde GitHub\n- Correcciones",
		URL:   "https://github.com/" + update.Repo + "/releases",
	}}
}

func (d *demoUpdater) Repo() string          { return update.Repo }
func (d *demoUpdater) Status() update.Status { return d.st }

func (d *demoUpdater) Check(bool) (update.Status, error) {
	time.Sleep(700 * time.Millisecond)
	d.st.Checked = time.Now()
	return d.st, nil
}

func (d *demoUpdater) Install(_ bool, progress func(done, total int64), out io.Writer) error {
	const total = 6 << 20
	for done := int64(0); done < total; done += 384 << 10 {
		progress(done, total)
		time.Sleep(60 * time.Millisecond)
	}
	progress(total, total)
	for _, l := range []string{
		"SHA-256 verificado: coincide con checksums.txt.",
		"Cerrados 1 agentes de la bandeja para actualizar.",
		"Deteniendo el servicio para actualizarlo…",
		`Copiando AppGuard a C:\Program Files\AppGuard`,
		"Registrando el servicio de vigilancia…",
		"Registrado en \"Aplicaciones instaladas\".",
		"Agente de avisos iniciado en la bandeja del sistema.",
		"AppGuard " + d.st.Latest + " instalado. (demostración: no se ha cambiado nada)",
	} {
		fmt.Fprintln(out, l)
		time.Sleep(150 * time.Millisecond)
	}
	d.st.Available = false
	return nil
}
