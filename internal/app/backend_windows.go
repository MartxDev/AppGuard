//go:build windows

// Package app conecta la interfaz gráfica con las piezas reales de Windows.
package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/discover"
	"appguard/internal/enforce"
	"appguard/internal/engine"
	"appguard/internal/events"
	"appguard/internal/history"
	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/safety"
	"appguard/internal/service"
	"appguard/internal/winutil"
)

// Backend implementa core.Backend sobre el sistema real.
type Backend struct{}

var _ core.Backend = Backend{}

func (Backend) IsDemo() bool { return false }

func (Backend) InstalledPrograms() ([]inventory.Program, error) {
	return inventory.InstalledPrograms(), nil
}
func (Backend) AppxPackages() ([]inventory.Appx, error) { return inventory.AppxPackages() }

func (Backend) DirSize(path string) (int64, error) {
	return inventory.DirSize(path, 400000, 20*time.Second)
}
func (Backend) ProcessGroups() ([]inventory.ProcGroup, error) { return inventory.ProcessGroups() }

func (Backend) ValidateRule(r config.ProcessRule) error {
	return safety.ValidateRule(r, winutil.Roots())
}

func (b Backend) PreviewRule(r config.ProcessRule) ([]inventory.ProcGroup, error) {
	if err := b.ValidateRule(r); err != nil {
		return nil, err
	}
	return inventory.MatchingGroups([]config.ProcessRule{r})
}

func prop(r discover.Result) core.Proposal {
	return core.Proposal{Target: r.Target, Warnings: r.Warnings}
}

func (Backend) FromProgram(p inventory.Program) (core.Proposal, error) {
	return prop(discover.FromProgram(p, discover.NewEnv())), nil
}

func (Backend) FromAppx(a inventory.Appx) (core.Proposal, error) {
	return prop(discover.FromAppx(a, discover.NewEnv())), nil
}

func (Backend) FromProcesses(gs []inventory.ProcGroup) (core.Proposal, error) {
	return prop(discover.FromProcesses(gs, discover.NewEnv())), nil
}

func (Backend) FromRule(r config.ProcessRule, name string) (core.Proposal, error) {
	res, err := discover.FromRule(r, name, discover.NewEnv())
	if err != nil {
		return core.Proposal{}, err
	}
	return prop(res), nil
}

func (Backend) Validate(t *config.Target) ([]error, []string) {
	return safety.ValidateTarget(t, winutil.Roots())
}

func (Backend) LoadConfig() (*config.Config, error) { return config.Load(config.ConfigPath()) }

func (Backend) SaveConfig(c *config.Config) error {
	if _, err := os.Stat(config.DataDir()); err != nil {
		if err := service.PrepareDataDir(); err != nil {
			return err
		}
	}
	return config.Save(config.ConfigPath(), c)
}

func (Backend) LoadState() *config.State { return config.LoadState(config.StatePath()) }

func newLog(on func(logx.Entry)) *logx.Logger {
	l := logx.New(config.LogPath())
	l.AddSink(on)
	return l
}

func (Backend) Apply(t config.Target, dry bool, on func(logx.Entry)) core.ApplyResult {
	log := newLog(on)
	defer log.Close()
	reason := "aplicado desde la interfaz"
	if dry {
		reason = "simulación desde la interfaz"
	}
	start := time.Now()
	var dirs []string
	var before int64
	if !dry && t.Action.Removes() {
		restorePoint(t, log)
		dirs = appDirs(t)
		before = sizeOf(dirs)
	}
	rep := enforce.Enforce(t, enforce.Options{DryRun: dry, Reason: reason, Log: log})
	var freed int64
	if len(dirs) > 0 {
		if after := sizeOf(dirs); before > after {
			freed = before - after
		}
	}
	if !dry {
		r := history.Report{Time: start, TargetID: t.ID, Name: t.DisplayName, Action: string(t.Action),
			Killed: rep.Killed, Removed: rep.Removed, Pending: rep.Pending, Errors: rep.Errors, Remain: rep.Remaining,
			Freed: freed, BackupDir: backupDirSince(t.ID, start)}
		if _, err := history.SaveReport(config.ReportsDir(), r, 300); err != nil {
			log.Warnf("no se pudo guardar el informe: %v", err)
		}
	}
	if !dry && t.Action.Watches() {
		// Cuenta como una intervención más en las estadísticas de la app.
		now := time.Now()
		if _, err := config.UpdateState(config.StatePath(), func(s *config.State) {
			engine.RecordEnforce(s.Get(t.ID), now, nil, rep)
		}); err != nil {
			log.Warnf("no se pudieron guardar las estadísticas: %v", err)
		}
	}
	return core.ApplyResult{Killed: rep.Killed, Removed: rep.Removed, Pending: rep.Pending, Errors: rep.Errors, Remaining: rep.Remaining, Freed: freed}
}

// restorePoint crea un punto de restauración de Windows antes de desinstalar,
// si está activado en los ajustes. Si no se puede, se avisa y se sigue.
func restorePoint(t config.Target, log *logx.Logger) {
	cfg, err := config.Load(config.ConfigPath())
	if err == nil && !cfg.WantsRestorePoint() {
		return
	}
	log.Infof("creando un punto de restauración de Windows (puede tardar un poco)…")
	switch err := winutil.CreateRestorePoint("AppGuard: antes de desinstalar " + t.DisplayName); {
	case err == nil:
		log.Infof("✓ punto de restauración creado")
	case errors.Is(err, winutil.ErrRestorePointSkipped):
		log.Infof("sin punto de restauración nuevo: %v", err)
	default:
		log.Warnf("no se pudo crear el punto de restauración (se sigue igualmente): %v", err)
	}
}

// appDirs son las carpetas de la app que existen (con %LOCALAPPDATA% y
// compañía expandidos para cada perfil), para medir lo que se libera.
func appDirs(t config.Target) []string {
	roots := winutil.Roots()
	var out []string
	for _, d := range append(append([]string{}, t.InstallDirs...), t.ExtraPaths...) {
		for _, p := range discover.ExpandProfilePath(winutil.ExpandEnv(d), roots.Profiles) {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				out = append(out, p)
			}
		}
	}
	return out
}

func sizeOf(dirs []string) int64 {
	var n int64
	for _, d := range dirs {
		if s, err := inventory.DirSize(d, 400000, 20*time.Second); err == nil || errors.Is(err, inventory.ErrSizeLimit) {
			n += s
		}
	}
	return n
}

// backupDirSince es la carpeta de copias .reg que creó la aplicación que
// empezó en start (el pipeline la nombra <fecha>_<id>).
func backupDirSince(id string, start time.Time) string {
	bs, _ := history.ListBackups(config.BackupDir(), nil)
	for _, b := range bs {
		if b.TargetID == id && !b.Time.Before(start.Truncate(time.Second)) {
			return b.Dir
		}
	}
	return ""
}

func (Backend) Reports(n int) ([]history.Report, error) {
	return history.LoadReports(config.ReportsDir(), n)
}

func (b Backend) Backups() ([]history.Backup, error) {
	reps, _ := b.Reports(0)
	cfg, _ := b.LoadConfig()
	return history.ListBackups(config.BackupDir(), core.BackupNames(reps, cfg))
}

func (Backend) RestoreBackup(bk history.Backup) []string {
	// Solo se importan copias de la carpeta de AppGuard.
	if !strings.EqualFold(filepath.Dir(filepath.Clean(bk.Dir)), filepath.Clean(config.BackupDir())) {
		return []string{"la copia no está en " + config.BackupDir()}
	}
	if len(bk.Files) == 0 {
		return []string{history.ErrNoFiles.Error()}
	}
	l := logx.New(config.LogPath())
	defer l.Close()
	var errs []string
	for _, f := range bk.Files {
		if err := winutil.ImportReg(f); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", history.KeyName(f), err))
			l.Warnf("restaurar %s: %v", f, err)
			continue
		}
		l.Infof("✓ restaurada la clave %s (copia de %s)", history.KeyName(f), bk.Name)
	}
	return errs
}

func (b Backend) ExportConfig(path string) error {
	cfg, err := b.LoadConfig()
	if err != nil {
		return err
	}
	return config.Save(path, cfg)
}

func (b Backend) ImportConfig(path string) (int, int, []string, error) {
	src, skipped, err := core.ReadImport(path, b.Validate)
	if err != nil {
		return 0, 0, nil, err
	}
	cfg, err := b.LoadConfig()
	if err != nil {
		return 0, 0, skipped, err
	}
	added, replaced := cfg.MergeTargets(src)
	if err := b.SaveConfig(cfg); err != nil {
		return 0, 0, skipped, err
	}
	_ = b.NotifyService()
	return added, replaced, skipped, nil
}

func (Backend) Unblock(t config.Target, on func(logx.Entry)) []string {
	log := newLog(on)
	defer log.Close()
	return enforce.Unblock(t, log)
}

func (Backend) ServiceStatus() string { return service.Status() }

func (Backend) ServiceAction(action string) (string, error) {
	var out bytes.Buffer
	var err error
	switch action {
	case "install":
		err = service.Install(&out)
	case "start":
		err = service.Start()
		if err == nil {
			out.WriteString("Servicio iniciado.")
		}
	case "stop":
		err = service.Stop()
		if err == nil {
			out.WriteString("Servicio detenido.")
		}
	case "uninstall":
		err = service.Uninstall(&out, false)
	case "purge":
		err = UnblockAll(&out)
		if err == nil {
			err = service.Uninstall(&out, true)
		}
	default:
		err = fmt.Errorf("acción desconocida: %s", action)
	}
	return out.String(), err
}

// UnblockAll quita los bloqueos de todos los objetivos configurados.
func UnblockAll(out *bytes.Buffer) error {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		return err
	}
	log := logx.New(config.LogPath())
	defer log.Close()
	log.AddSink(func(e logx.Entry) { out.WriteString(e.Msg + "\n") })
	for _, t := range cfg.Targets {
		for _, e := range enforce.Unblock(t, log) {
			fmt.Fprintf(out, "Aviso: %s\n", e)
		}
	}
	return nil
}

func (Backend) NotifyService() error { return service.NotifyReload() }

func (Backend) LogTail(n int) ([]string, error) { return logx.Tail(config.LogPath(), n) }

func (Backend) BlockedTail(n int) ([]string, error) { return logx.Tail(service.BlockedLogPath(), n) }

func (Backend) RecentEvents(n int) ([]events.Event, error) {
	return core.MergeEvents(events.Recent(config.EventsPath(), n), config.BlockedLogPath(), n), nil
}
