package gui

import (
	"fmt"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"

	"appguard/internal/config"
)

type reviewMode int

const (
	reviewBlock reviewMode = iota
	reviewEdit
	reviewUninstall
)

type reviewSection struct {
	key, title, note string
	icon             iconName
	labels           []string
	removeOnly       bool
	checks           []widget.Bool
	all              widget.Clickable
}

// reviewView muestra lo que se ha detectado para que el usuario elija.
type reviewView struct {
	a        *App
	mode     reviewMode
	base     config.Target
	warnings []string
	name     widget.Editor
	list     widget.List
	sections []*reviewSection

	actKill, actRemove widget.Clickable
	cut, ifeo, tomb    widget.Bool

	errs     []error
	warns    []string
	valSeq   int
	valDirty bool

	dryBtn, saveBtn, applyBtn widget.Clickable
	saving                    bool
}

func newReview(a *App, t config.Target, warnings []string, mode reviewMode) *reviewView {
	v := &reviewView{a: a, mode: mode, base: t, warnings: warnings, valDirty: true}
	if mode == reviewUninstall {
		v.base.Action = config.ActionUninstall
		v.base.Enabled = false
		v.base.BlockIFEO, v.base.Tombstone = false, false
	}
	v.name.SingleLine = true
	v.name.SetText(t.DisplayName)
	v.list.Axis = layout.Vertical
	v.cut.Value, v.ifeo.Value, v.tomb.Value = v.base.CutPersistence, v.base.BlockIFEO, v.base.Tombstone
	v.buildSections()
	return v
}

func (v *reviewView) Title() string {
	switch v.mode {
	case reviewEdit:
		return "Editar"
	case reviewUninstall:
		return "Revisar desinstalación"
	}
	return "Revisar"
}

func (v *reviewView) buildSections() {
	t := v.base
	add := func(key, title, note string, ic iconName, removeOnly bool, labels []string) {
		if len(labels) == 0 {
			return
		}
		s := &reviewSection{key: key, title: title, note: note, icon: ic, labels: labels, removeOnly: removeOnly}
		s.checks = make([]widget.Bool, len(labels))
		for i := range s.checks {
			s.checks[i].Value = true
		}
		v.sections = append(v.sections, s)
	}
	var l []string
	for _, x := range t.ProcessRules {
		l = append(l, x.String())
	}
	rulesTitle := "Reglas de procesos"
	rulesNote := "Los procesos que coincidan se finalizan en cuanto aparecen."
	if v.mode == reviewUninstall {
		rulesTitle, rulesNote = "Procesos que se finalizan", "Se cierran antes de desinstalar para que no bloqueen archivos."
	}
	add("rules", rulesTitle, rulesNote, icCPU, false, l)
	if v.mode != reviewUninstall {
		add("ifeo", "Ejecutables bloqueados por nombre", "Windows no los dejará abrir aunque se reinstalen en otra carpeta (IFEO).", icBan, false, t.IFEONames)
	}
	add("services", "Servicios", "Se detienen y deshabilitan; al desinstalar, se eliminan.", icMonitor, false, t.Services)
	add("tasks", "Tareas programadas", "", icClock, false, t.ScheduledTasks)
	l = nil
	for _, x := range t.RunEntries {
		l = append(l, x.Name+"  →  "+x.Value)
	}
	add("runs", "Inicio automático", "", icZap, false, l)
	l = nil
	for _, x := range t.Uninstall {
		l = append(l, x.DisplayName+"  ("+x.Key+")")
	}
	add("uninstall", "Programa instalado", "Se ejecuta su desinstalador oficial en modo silencioso.", icPackage, true, l)
	dirsNote := "Se borran y, si eliges bloquear, se impide reinstalar en ellas."
	if v.mode == reviewUninstall {
		dirsNote = "Se borran por completo."
	}
	add("dirs", "Carpetas de instalación", dirsNote, icFolder, true, t.InstallDirs)
	add("extra", "Datos de la app", "Carpetas en AppData, ProgramData… de todos los usuarios.", icFolder, true, t.ExtraPaths)
	add("keys", "Claves de registro", "Se guarda una copia .reg antes de borrarlas.", icKey, true, t.RegistryKeys)
	l = nil
	for _, x := range t.Appx {
		l = append(l, x.Name)
	}
	add("appx", "Paquetes de la Microsoft Store", "Se quitan para todos los usuarios.", icLayers, true, l)
}

func keepMask[T any](in []T, s *reviewSection) []T {
	if s == nil {
		return in
	}
	var out []T
	for i, x := range in {
		if i < len(s.checks) && s.checks[i].Value {
			out = append(out, x)
		}
	}
	return out
}

func (v *reviewView) section(key string) *reviewSection {
	for _, s := range v.sections {
		if s.key == key {
			return s
		}
	}
	return nil
}

// target construye el objetivo con lo marcado.
func (v *reviewView) target() config.Target {
	t := v.base
	if n := strings.TrimSpace(v.name.Text()); n != "" {
		t.DisplayName = n
	}
	t.CutPersistence, t.BlockIFEO, t.Tombstone = v.cut.Value, v.ifeo.Value, v.tomb.Value
	if v.mode == reviewUninstall {
		t.BlockIFEO, t.Tombstone, t.CutPersistence = false, false, true
	}
	t.ProcessRules = keepMask(t.ProcessRules, v.section("rules"))
	t.IFEONames = keepMask(t.IFEONames, v.section("ifeo"))
	t.Services = keepMask(t.Services, v.section("services"))
	t.ScheduledTasks = keepMask(t.ScheduledTasks, v.section("tasks"))
	t.RunEntries = keepMask(t.RunEntries, v.section("runs"))
	t.Uninstall = keepMask(t.Uninstall, v.section("uninstall"))
	t.InstallDirs = keepMask(t.InstallDirs, v.section("dirs"))
	t.ExtraPaths = keepMask(t.ExtraPaths, v.section("extra"))
	t.RegistryKeys = keepMask(t.RegistryKeys, v.section("keys"))
	t.Appx = keepMask(t.Appx, v.section("appx"))
	return t
}

func (v *reviewView) validate() {
	a := v.a
	v.valDirty = false
	v.valSeq++
	seq := v.valSeq
	t := v.target()
	a.async(func() func() {
		errs, warns := a.b.Validate(&t)
		return func() {
			if seq == v.valSeq {
				v.errs, v.warns = errs, warns
			}
		}
	})
}

func (v *reviewView) handle(gtx C) {
	a := v.a
	for {
		ev, ok := v.name.Update(gtx)
		if !ok {
			break
		}
		if _, ch := ev.(widget.ChangeEvent); ch {
			v.valDirty = true
		}
	}
	if v.actKill.Clicked(gtx) && v.base.Action != config.ActionKill {
		v.base.Action = config.ActionKill
		v.valDirty = true
	}
	if v.actRemove.Clicked(gtx) && v.base.Action != config.ActionRemove {
		v.base.Action = config.ActionRemove
		v.tomb.Value = len(v.base.InstallDirs) > 0
		v.valDirty = true
	}
	for _, b := range []*widget.Bool{&v.cut, &v.ifeo, &v.tomb} {
		if b.Update(gtx) {
			v.valDirty = true
		}
	}
	for _, s := range v.sections {
		for i := range s.checks {
			if s.checks[i].Update(gtx) {
				v.valDirty = true
			}
		}
		if s.all.Clicked(gtx) {
			on := !allChecked(s)
			for i := range s.checks {
				s.checks[i].Value = on
			}
			v.valDirty = true
		}
	}
	if v.valDirty {
		v.validate()
	}
	if v.saving {
		return
	}
	t := v.target()
	blocked := len(v.errs) > 0
	if v.dryBtn.Clicked(gtx) && !blocked {
		a.push(newRun(a, t, runDry, false))
	}
	if v.saveBtn.Clicked(gtx) && !blocked {
		if v.mode == reviewUninstall {
			return
		}
		v.save(t)
	}
	if v.applyBtn.Clicked(gtx) && !blocked {
		if v.mode == reviewUninstall {
			a.confirm("¿Desinstalar "+t.DisplayName+" por completo?",
				"Se ejecutará su desinstalador y se borrará todo lo marcado: archivos, datos de usuario, registro (con copia .reg), servicios, tareas y accesos directos. No se puede deshacer.",
				"Desinstalar", true, "", func(bool) { a.push(newRun(a, t, runUninstall, false)) })
			return
		}
		a.push(newRun(a, t, runApply, true))
	}
}

func allChecked(s *reviewSection) bool {
	for i := range s.checks {
		if !s.checks[i].Value {
			return false
		}
	}
	return true
}

func (v *reviewView) save(t config.Target) {
	a := v.a
	v.saving = true
	a.async(func() func() {
		cfg, err := a.b.LoadConfig()
		if err == nil {
			cfg.Upsert(t)
			err = a.b.SaveConfig(cfg)
		}
		if err == nil {
			_ = a.b.NotifyService()
		}
		return func() {
			v.saving = false
			if err != nil {
				a.toast(toastError, "No se pudo guardar", err.Error())
				return
			}
			a.toast(toastSuccess, t.DisplayName+" guardada", "El servicio la vigilará y actuará en cuanto la detecte.")
			a.refreshGlobal()
			a.goRoot("block")
			a.goRoot("targets")
			if tv, ok := a.section().top().(*targetsView); ok {
				tv.sel = t.ID
			}
		}
	})
}

func (v *reviewView) Layout(gtx C) D {
	a := v.a
	v.handle(gtx)
	t := v.base
	title := "Revisa lo que se ha encontrado"
	sub := "Desmarca lo que no quieras que se toque. Las rutas y claves peligrosas ya se han descartado por seguridad."
	if v.mode == reviewEdit {
		title = "Editar " + t.DisplayName
	}
	if v.mode == reviewUninstall {
		title = "Desinstalar " + t.DisplayName
		sub = "Esto es lo que se eliminará. Desmarca lo que quieras conservar. AppGuard no dejará la app vigilada ni bloqueada."
	}
	items := []layout.Widget{
		a.header(title, sub),
		v.nameField,
	}
	for _, w := range v.warnings {
		w := w
		items = append(items, func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return a.callout(gtx, colWarning, icAlert, "", w) })
		})
	}
	if v.mode != reviewUninstall {
		items = append(items, gap(20), a.sectionTitle("Qué hacer con ella"), v.actionPicker, gap(12), v.options)
	}
	items = append(items, gap(24), a.sectionTitle("Lo que se ha encontrado"))
	if len(v.sections) == 0 {
		items = append(items, func(gtx C) D {
			return a.callout(gtx, colAccent, icInfo, "No se encontró nada más", "Solo se usará el nombre de la app.")
		})
	}
	for _, s := range v.sections {
		s := s
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return v.sectionCard(gtx, s) })
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D { return a.scrollPage(gtx, &v.list, items...) }),
		layout.Rigid(func(gtx C) D { return hline(gtx, colBorder) }),
		layout.Rigid(func(gtx C) D {
			d := v.footer(gtx)
			a.footerH = d.Size.Y // los avisos flotantes se colocan por encima
			return d
		}),
	)
}

func (v *reviewView) nameField(gtx C) D {
	a := v.a
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(120)
			return a.label("Nombre", sizeBody, colMuted)(gtx)
		}),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
			return a.input(gtx, &v.name, "Nombre de la app", "")
		}),
		layout.Rigid(func(gtx C) D {
			if v.base.Publisher == "" {
				return D{}
			}
			return layout.Inset{Left: 12}.Layout(gtx, a.label(v.base.Publisher, sizeSmall, colPlaceholder))
		}),
	)
}

func (v *reviewView) actionPicker(gtx C) D {
	a := v.a
	return grid(gtx, columns(gtx, 320, 2), 12, 12,
		func(gtx C) D {
			return a.radioCard(gtx, &v.actKill, v.base.Action == config.ActionKill, icZap, "Solo finalizar sus procesos",
				"Cada vez que aparezca, se cierra al instante (aunque se relance). No borra nada.")
		},
		func(gtx C) D {
			return a.radioCard(gtx, &v.actRemove, v.base.Action == config.ActionRemove, icBan, "Desinstalar a fondo y bloquear",
				"Finaliza, ejecuta su desinstalador, borra todos sus restos y evita que se vuelva a instalar o abrir.")
		},
	)
}

func (v *reviewView) options(gtx C) D {
	a := v.a
	row := func(b *widget.Bool, title, sub string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(a.label(title, sizeBody, colText)),
							layout.Rigid(a.para(sub, sizeSmall, colPlaceholder)),
						)
					}),
					layout.Rigid(spacer(16, 0)),
					layout.Rigid(func(gtx C) D { return a.toggle(gtx, b, false) }),
				)
			})
		}
	}
	var rows []layout.FlexChild
	add := func(w layout.Widget) {
		if len(rows) > 0 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }))
		}
		rows = append(rows, layout.Rigid(w))
	}
	if v.base.Action == config.ActionKill {
		add(row(&v.cut, "Cortar lo que la vuelve a abrir", "Deshabilita sus servicios, tareas programadas e inicio automático."))
	}
	add(row(&v.ifeo, "Impedir que se abra por nombre", "Windows bloqueará sus ejecutables aunque se reinstalen en otra carpeta."))
	if v.base.Action == config.ActionRemove {
		add(row(&v.tomb, "Bloquear la carpeta de instalación", "Tras borrarla, deja un bloqueo que impide reinstalar en ella."))
	}
	return panel(gtx, colSurface, colBorder, 12, 14, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (v *reviewView) sectionCard(gtx C, s *reviewSection) D {
	a := v.a
	disabled := s.removeOnly && v.base.Action == config.ActionKill && v.mode != reviewUninstall
	n := 0
	for i := range s.checks {
		if s.checks[i].Value {
			n++
		}
	}
	return panel(gtx, colSurface, colBorder, 12, 0, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return s.all.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(iconW(s.icon, 16, colMuted)),
							layout.Rigid(spacer(10, 0)),
							layout.Flexed(1, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(a.bold(s.title, sizeBody, colText)),
									layout.Rigid(func(gtx C) D {
										note := s.note
										if disabled {
											note = "Solo se usa con \"Desinstalar a fondo y bloquear\"."
										}
										if note == "" {
											return D{}
										}
										return a.text(gtx, textStyle{size: sizeSmall, color: colPlaceholder, lines: 2}, note)
									}),
								)
							}),
							layout.Rigid(func(gtx C) D {
								lab := fmt.Sprintf("%d de %d", n, len(s.checks))
								return a.text(gtx, textStyle{size: sizeSmall, color: colMuted, weight: font.Medium, lines: 1}, lab)
							}),
						)
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return hline(gtx, colBorderSoft) }),
			layout.Rigid(func(gtx C) D {
				var rows []layout.FlexChild
				for i := range s.labels {
					i := i
					rows = append(rows, layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 6, Bottom: 6, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
							return v.itemRow(gtx, &s.checks[i], s.labels[i], disabled)
						})
					}))
				}
				return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				})
			}),
		)
	})
}

func (v *reviewView) itemRow(gtx C, b *widget.Bool, label string, disabled bool) D {
	a := v.a
	if disabled {
		gtx = gtx.Disabled()
	}
	return b.Layout(gtx, func(gtx C) D {
		fg := colText
		if disabled || !b.Value {
			fg = colPlaceholder
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.checkboxBox(gtx, b.Value, b.Hovered()) }),
			layout.Rigid(spacer(10, 0)),
			layout.Flexed(1, func(gtx C) D {
				if !disabled {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				return a.text(gtx, textStyle{size: sizeSmall, color: fg, mono: true, lines: 1}, label)
			}),
		)
	})
}

func (v *reviewView) footer(gtx C) D {
	a := v.a
	paintBg(gtx, colSurface)
	return layout.Inset{Top: 12, Bottom: 12, Left: 32, Right: 32}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				switch {
				case len(v.errs) > 0:
					msgs := make([]string, len(v.errs))
					for i, e := range v.errs {
						msgs[i] = e.Error()
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icAlert, 15, colError)),
						layout.Rigid(spacer(8, 0)),
						layout.Flexed(1, func(gtx C) D {
							return a.text(gtx, textStyle{size: sizeSmall, color: colError, lines: 2}, strings.Join(msgs, " · "))
						}),
					)
				case len(v.warns) > 0:
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(iconW(icInfo, 15, colWarning)),
						layout.Rigid(spacer(8, 0)),
						layout.Flexed(1, func(gtx C) D {
							return a.text(gtx, textStyle{size: sizeSmall, color: colWarning, lines: 2}, strings.Join(v.warns, " · "))
						}),
					)
				}
				return a.label(v.summary(), sizeSmall, colMuted)(gtx)
			}),
			layout.Rigid(spacer(16, 0)),
			layout.Rigid(func(gtx C) D { return v.buttons(gtx) }),
		)
	})
}

func (v *reviewView) summary() string {
	t := v.target()
	parts := []string{}
	if n := len(t.ProcessRules); n > 0 {
		parts = append(parts, plural(n, "regla", "reglas"))
	}
	if t.Action.Removes() {
		if n := len(t.InstallDirs) + len(t.ExtraPaths); n > 0 {
			parts = append(parts, plural(n, "carpeta", "carpetas"))
		}
		if n := len(t.RegistryKeys); n > 0 {
			parts = append(parts, plural(n, "clave", "claves"))
		}
	}
	if n := len(t.Services) + len(t.ScheduledTasks) + len(t.RunEntries); n > 0 {
		parts = append(parts, plural(n, "arranque automático", "arranques automáticos"))
	}
	if len(parts) == 0 {
		return t.Action.Label()
	}
	return t.Action.Label() + " · " + strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (v *reviewView) buttons(gtx C) D {
	a := v.a
	dis := len(v.errs) > 0 || v.saving
	if v.mode == reviewUninstall {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.button(gtx, &v.dryBtn, "Simular", btnOpts{icon: icEye, disabled: dis}) }),
			layout.Rigid(spacer(8, 0)),
			layout.Rigid(func(gtx C) D {
				return a.button(gtx, &v.applyBtn, "Desinstalar ahora", btnOpts{kind: btnDanger, icon: icTrash, disabled: dis})
			}),
		)
	}
	save, apply := "Guardar y vigilar", "Aplicar ahora y vigilar"
	if v.mode == reviewEdit {
		save, apply = "Guardar cambios", "Guardar y aplicar"
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.button(gtx, &v.dryBtn, "Simular", btnOpts{icon: icEye, disabled: dis}) }),
		layout.Rigid(spacer(8, 0)),
		layout.Rigid(func(gtx C) D { return a.button(gtx, &v.saveBtn, save, btnOpts{icon: icShield, disabled: dis}) }),
		layout.Rigid(spacer(8, 0)),
		layout.Rigid(func(gtx C) D {
			return a.button(gtx, &v.applyBtn, apply, btnOpts{kind: btnPrimary, icon: icZap, disabled: dis})
		}),
	)
}
