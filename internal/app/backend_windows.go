//go:build windows

// Package app conecta las interfaces (TUI y GUI) con las piezas reales de Windows.
package app

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/discover"
	"appguard/internal/enforce"
	"appguard/internal/engine"
	"appguard/internal/events"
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
	rep := enforce.Enforce(t, enforce.Options{DryRun: dry, Reason: reason, Log: log})
	if !dry && t.Action.Watches() {
		// Cuenta como una intervención más en las estadísticas de la app.
		now := time.Now()
		if _, err := config.UpdateState(config.StatePath(), func(s *config.State) {
			engine.RecordEnforce(s.Get(t.ID), now, nil, rep)
		}); err != nil {
			log.Warnf("no se pudieron guardar las estadísticas: %v", err)
		}
	}
	return core.ApplyResult{Killed: rep.Killed, Removed: rep.Removed, Pending: rep.Pending, Errors: rep.Errors, Remaining: rep.Remaining}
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
