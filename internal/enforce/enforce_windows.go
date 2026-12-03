//go:build windows

// Package enforce ejecuta el pipeline sobre un objetivo:
//
//  1. cortar la persistencia (servicios, tareas, Run);
//  2. suspender y finalizar todos sus procesos;
//  3. desinstalador oficial silencioso;
//  4. limpieza forzada (archivos, registro con copia, servicios, tareas,
//     accesos directos, Windows Installer, Appx);
//  5. bloqueo (IFEO, tombstone, desaprovisionado Appx).
//
// Con Action=kill solo se hacen los pasos 1 (si CutPersistence), 2 e IFEO.
// Con Action=uninstall (desinstalación limpia) se hacen los pasos 1 a 4 y
// nunca el 5: la app se elimina sin dejar rastro, pero no se bloquea.
package enforce

import (
	"fmt"
	"os"
	"strings"
	"time"

	"appguard/internal/block"
	"appguard/internal/config"
	"appguard/internal/discover"
	"appguard/internal/logx"
	"appguard/internal/persist"
	"appguard/internal/proc"
	"appguard/internal/rules"
	"appguard/internal/safety"
	"appguard/internal/uninstall"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// Options controla una ejecución.
type Options struct {
	DryRun       bool
	SkipOfficial bool // no volver a lanzar el desinstalador oficial (backoff)
	Reason       string
	Log          *logx.Logger
}

// Report resume lo ocurrido.
type Report struct {
	Plan        *discover.Plan
	Killed      []string
	Removed     []string
	Pending     []string
	Errors      []string
	OfficialRan bool
	Remaining   []string
}

// MutexName es el nombre del mutex global de un objetivo.
func MutexName(id string) string { return "AppGuard-" + id }

type runner struct {
	t    config.Target
	opts Options
	rep  *Report
	tag  string
}

func (r *runner) info(format string, args ...any) {
	r.opts.Log.Infof(r.tag+format, args...)
}

func (r *runner) warn(format string, args ...any) {
	r.opts.Log.Warnf(r.tag+format, args...)
}

// act ejecuta (o simula) una acción y la registra.
func (r *runner) act(desc string, fn func() error) bool {
	if r.opts.DryRun {
		r.info("[SIMULACIÓN] %s", desc)
		return true
	}
	if err := fn(); err != nil {
		msg := fmt.Sprintf("%s: %v", desc, err)
		r.rep.Errors = append(r.rep.Errors, msg)
		r.warn("✗ %s", msg)
		return false
	}
	r.info("✓ %s", desc)
	return true
}

// MatchProcs devuelve los procesos del objetivo: por reglas o por estar en
// sus carpetas de instalación.
func MatchProcs(all []*proc.Proc, t config.Target, installDirs []string) []*proc.Proc {
	var out []*proc.Proc
	for _, p := range all {
		if safety.IsCritical(p.Name) {
			continue
		}
		if rules.MatchAny(t.ProcessRules, p) || (len(installDirs) > 0 && proc.InDirs(p, installDirs)) {
			out = append(out, p)
		}
	}
	return out
}

// killRounds finaliza los procesos del objetivo (y sus hijos) en varias
// rondas hasta que no queda ninguno.
func (r *runner) killRounds(pl *discover.Plan, extraPIDs []uint32) {
	for round := 1; round <= 5; round++ {
		all, err := proc.Snapshot()
		if err != nil {
			r.warn("no se pudo enumerar procesos: %v", err)
			return
		}
		hit := MatchProcs(all, r.t, pl.InstallDirs)
		for _, pid := range extraPIDs {
			for _, p := range all {
				if p.PID == pid && !safety.IsCritical(p.Name) {
					hit = append(hit, p)
				}
			}
		}
		if len(hit) == 0 {
			if round == 1 {
				r.info("no hay procesos en ejecución")
			}
			return
		}
		hit = append(hit, proc.Descendants(all, hit)...)
		if r.opts.DryRun {
			for _, p := range hit {
				r.info("[SIMULACIÓN] finalizar %s (%d) %s", p.Name, p.PID, p.ExePath())
			}
			return
		}
		res := proc.Kill(hit)
		r.rep.Killed = append(r.rep.Killed, res.Killed...)
		if len(res.Killed) > 0 {
			r.info("✓ finalizados (ronda %d): %s", round, strings.Join(res.Killed, ", "))
		}
		for _, f := range res.Failed {
			r.warn("✗ no se pudo finalizar %s", f)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func (r *runner) cutPersistence(pl *discover.Plan) []uint32 {
	var pids []uint32
	for _, s := range pl.Services {
		if pid := persist.ServicePID(s.Name); pid != 0 {
			pids = append(pids, pid)
		}
		s := s
		r.act("detener y deshabilitar el servicio "+s.Name, func() error { return persist.StopAndDisable(s.Name) })
	}
	for _, t := range pl.Tasks {
		if !t.Enabled {
			continue
		}
		t := t
		r.act("deshabilitar la tarea programada "+t.Path, func() error { return persist.DisableTask(t.Path) })
	}
	for _, e := range pl.RunEntries {
		e := e
		r.act("quitar el inicio automático \""+e.Name+"\" ("+e.Key+")", func() error { return persist.DeleteRunEntry(e) })
	}
	return pids
}

func (r *runner) applyIFEO(names []string) {
	for _, n := range names {
		if block.IFEOIntact(n) {
			continue
		}
		n := n
		r.act("bloquear la ejecución de "+n+" (IFEO)", func() error { return block.SetIFEO(n) })
	}
}

// Enforce aplica el pipeline a un objetivo.
func Enforce(t config.Target, opts Options) *Report {
	rep := &Report{}
	if t.Action == config.ActionUninstall {
		// Una desinstalación limpia nunca deja bloqueos.
		t.BlockIFEO, t.Tombstone = false, false
	}
	r := &runner{t: t, opts: opts, rep: rep, tag: "[" + t.DisplayName + "] "}
	release, err := winutil.GlobalMutex(MutexName(t.ID), 5*time.Minute)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		r.warn("%v", err)
		return rep
	}
	defer release()
	winutil.EnableAdminPrivileges()

	if opts.Reason != "" {
		r.info("inicio (%s) — acción: %s", opts.Reason, t.Action.Label())
	}
	env := discover.NewEnv()
	pl := discover.BuildPlan(t, env)
	rep.Plan = pl
	for _, x := range pl.Rejected {
		r.warn("omitido por seguridad: %s", x)
	}

	// 1. Persistencia.
	var svcPIDs []uint32
	if t.Action.Removes() || t.CutPersistence {
		svcPIDs = r.cutPersistence(pl)
	}
	// 2. Procesos.
	r.killRounds(pl, svcPIDs)

	if t.Action == config.ActionKill {
		if t.BlockIFEO {
			r.applyIFEO(pl.IFEONames)
		}
		r.finish(t, env)
		return rep
	}

	// 3. Desinstalador oficial.
	if len(pl.Uninstall) > 0 {
		if opts.SkipOfficial {
			r.info("se omite el desinstalador oficial (ya se ejecutó hace poco); limpieza forzada directa")
		} else {
			for _, u := range pl.Uninstall {
				u := u
				desc := "ejecutar el desinstalador oficial de " + u.DisplayName
				if opts.DryRun {
					cmd, typ, err := uninstall.SilentCommand(u, "")
					if err != nil {
						r.info("[SIMULACIÓN] %s: no disponible (%v)", desc, err)
					} else {
						r.info("[SIMULACIÓN] %s [%s]: %s", desc, typ, cmd)
					}
					continue
				}
				r.info("%s (máx. %s)…", desc, uninstall.OfficialTimeout)
				cmd, err := uninstall.RunOfficial(u)
				rep.OfficialRan = true
				if err != nil {
					r.warn("el desinstalador oficial falló (%v); se continúa con la limpieza forzada", err)
				} else {
					r.info("✓ desinstalador oficial terminado: %s", cmd)
				}
			}
			if rep.OfficialRan {
				// El sistema ha cambiado: se recalcula el plan.
				env = discover.NewEnv()
				pl = discover.BuildPlan(t, env)
				rep.Plan = pl
				r.killRounds(pl, nil)
			}
		}
	}

	// 4. Limpieza forzada.
	for _, s := range pl.Services {
		s := s
		r.act("eliminar el servicio "+s.Name, func() error { return persist.DeleteService(s) })
	}
	for _, tk := range pl.Tasks {
		tk := tk
		r.act("eliminar la tarea programada "+tk.Path, func() error { return persist.DeleteTask(tk) })
	}
	for _, a := range pl.Appx {
		a := a
		if a.PackageFamilyName == "" && !opts.DryRun {
			if fam, ok := uninstall.AppxInfo(a.Name); ok {
				a.PackageFamilyName = fam
			}
		}
		r.act("desinstalar el paquete de la Store "+a.Name+" (todos los usuarios)", func() error {
			left, err := uninstall.RemoveAppx(a.Name)
			if err == nil && left {
				return fmt.Errorf("el paquete sigue presente")
			}
			return err
		})
		if a.PackageFamilyName != "" && t.Action != config.ActionUninstall {
			r.act("impedir que Windows reaprovisione "+a.PackageFamilyName, func() error { return block.Deprovision(a.PackageFamilyName) })
		}
	}
	r.killRounds(pl, nil)
	for _, prog := range pl.FirewallApps {
		prog := prog
		r.act("quitar las reglas del firewall de "+prog, func() error { return uninstall.DeleteFirewallRules(prog) })
	}
	for _, d := range pl.Dirs {
		d := d
		r.act("borrar "+d, func() error {
			pending, err := winutil.ForceRemoveAll(d)
			if len(pending) > 0 {
				rep.Pending = append(rep.Pending, pending...)
				r.warn("%d elementos en uso en %s se borrarán al reiniciar", len(pending), d)
			}
			if err == nil {
				rep.Removed = append(rep.Removed, d)
			}
			return err
		})
	}
	for _, s := range pl.Shortcuts {
		s := s
		r.act("borrar el acceso directo "+s, func() error { _, err := winutil.ForceRemoveAll(s); return err })
	}
	for _, f := range pl.EmptyFolders {
		f := f
		r.act("borrar la carpeta vacía del menú Inicio "+f, func() error { return os.Remove(f) })
	}
	if len(pl.RegistryKeys) > 0 {
		bdir := wpath.Join(config.BackupDir(), time.Now().Format("20060102-150405")+"_"+t.ID)
		for _, k := range pl.RegistryKeys {
			k := k
			r.act("borrar la clave "+k, func() error {
				if file, err := uninstall.BackupKey(k, bdir); err != nil {
					r.warn("no se pudo hacer copia de %s: %v", k, err)
				} else if file != "" {
					r.opts.Log.Debugf("copia: %s", file)
				}
				return winutil.DeleteKeyTree(k)
			})
		}
		if !opts.DryRun {
			r.info("copia de seguridad del registro en %s", bdir)
		}
	}

	// 5. Bloqueo.
	if t.BlockIFEO {
		r.applyIFEO(pl.IFEONames)
	}
	if t.Tombstone {
		for _, d := range pl.TombstoneDirs {
			d := d
			if block.IsTombstone(d) {
				continue
			}
			if !opts.DryRun && winutil.PathExists(d) {
				if ents, _ := os.ReadDir(d); len(ents) > 0 {
					r.warn("no se crea el bloqueo de carpeta en %s: quedan archivos (reinicio pendiente)", d)
					continue
				}
			}
			r.act("bloquear la carpeta "+d+" para impedir la reinstalación", func() error {
				return block.CreateTombstone(d, t.ID, env.Roots)
			})
		}
	}
	r.finish(t, env)
	return rep
}

// finish comprueba qué queda tras la ejecución.
func (r *runner) finish(t config.Target, env *discover.Env) {
	if r.opts.DryRun {
		r.info("simulación terminada: no se ha cambiado nada")
		return
	}
	pl := discover.BuildPlan(t, discover.NewEnv())
	all, _ := proc.Snapshot()
	running := MatchProcs(all, t, pl.InstallDirs)
	r.rep.Remaining = pl.Evidence(running)
	switch {
	case len(r.rep.Remaining) == 0 && len(r.rep.Pending) == 0:
		r.opts.Log.Eventf(logx.Info, "%sterminado: no quedan rastros (%d procesos finalizados)", r.tag, len(r.rep.Killed))
	case len(r.rep.Remaining) == 0:
		r.opts.Log.Eventf(logx.Warn, "%sterminado: %d elementos se borrarán al reiniciar", r.tag, len(r.rep.Pending))
	default:
		r.opts.Log.Eventf(logx.Warn, "%sterminado con restos: %s", r.tag, strings.Join(r.rep.Remaining, "; "))
	}
}

// Unblock deshace los bloqueos de un objetivo (IFEO, tombstones, Appx).
func Unblock(t config.Target, log *logx.Logger) []string {
	var errs []string
	tag := "[" + t.DisplayName + "] "
	env := discover.NewEnv()
	names := append([]string{}, t.IFEONames...)
	pl := discover.BuildPlan(t, env)
	names = append(names, pl.ExeNames...)
	seen := map[string]bool{}
	for _, n := range names {
		if seen[strings.ToLower(n)] || !block.IFEOIntact(n) {
			continue
		}
		seen[strings.ToLower(n)] = true
		if err := block.RemoveIFEO(n); err != nil {
			errs = append(errs, err.Error())
		} else {
			log.Infof("%s✓ desbloqueado %s (IFEO)", tag, n)
		}
	}
	for _, d := range t.InstallDirs {
		for _, x := range env.ExpandPath(d) {
			if block.HasMarker(x) {
				if err := block.RemoveTombstone(x); err != nil {
					errs = append(errs, err.Error())
				} else {
					log.Infof("%s✓ quitado el bloqueo de carpeta %s", tag, x)
				}
			}
		}
	}
	for _, a := range t.Appx {
		if a.PackageFamilyName != "" {
			if err := block.Reprovision(a.PackageFamilyName); err == nil {
				log.Infof("%s✓ quitada la marca de desaprovisionado de %s", tag, a.PackageFamilyName)
			}
		}
	}
	return errs
}
