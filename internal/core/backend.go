// Package core define lo que las interfaces (TUI y GUI) necesitan del
// sistema. Tiene una implementación real para Windows (internal/app) y otra de
// demostración que funciona en cualquier sistema sin tocar nada.
package core

import (
	"appguard/internal/config"
	"appguard/internal/events"
	"appguard/internal/inventory"
	"appguard/internal/logx"
)

// Proposal es un objetivo propuesto con avisos.
type Proposal struct {
	Target   config.Target
	Warnings []string
}

// ApplyResult resume una aplicación.
type ApplyResult struct {
	Killed, Removed, Pending, Errors, Remaining []string
}

// Clean indica que no quedan rastros ni errores.
func (r ApplyResult) Clean() bool { return len(r.Remaining) == 0 && len(r.Errors) == 0 }

// Backend es todo lo que una interfaz necesita del sistema.
type Backend interface {
	IsDemo() bool
	InstalledPrograms() ([]inventory.Program, error)
	AppxPackages() ([]inventory.Appx, error)
	// DirSize mide lo que ocupa una carpeta de instalación (puede tardar).
	DirSize(path string) (int64, error)
	ProcessGroups() ([]inventory.ProcGroup, error)
	ValidateRule(r config.ProcessRule) error
	PreviewRule(r config.ProcessRule) ([]inventory.ProcGroup, error)

	FromProgram(p inventory.Program) (Proposal, error)
	FromAppx(a inventory.Appx) (Proposal, error)
	FromProcesses(gs []inventory.ProcGroup) (Proposal, error)
	FromRule(r config.ProcessRule, name string) (Proposal, error)
	Validate(t *config.Target) (errs []error, warns []string)

	LoadConfig() (*config.Config, error)
	SaveConfig(c *config.Config) error
	LoadState() *config.State

	// Apply ejecuta el pipeline. Con Action=uninstall es una desinstalación
	// limpia puntual: no guarda nada ni deja la app vigilada.
	Apply(t config.Target, dryRun bool, onLine func(logx.Entry)) ApplyResult
	Unblock(t config.Target, onLine func(logx.Entry)) []string

	ServiceStatus() string
	ServiceAction(action string) (string, error) // install, start, stop, uninstall, purge
	NotifyService() error
	LogTail(n int) ([]string, error)
	BlockedTail(n int) ([]string, error)
	// RecentEvents devuelve lo último que ha hecho el servicio (y los
	// intentos de abrir apps bloqueadas), del más antiguo al más reciente.
	RecentEvents(n int) ([]events.Event, error)
}
