// Package tui es la interfaz de terminal de AppGuard (bubbletea). Habla con
// el sistema a través de Backend, que tiene una implementación real para
// Windows y otra de demostración para probar la navegación en cualquier SO.
package tui

import (
	"appguard/internal/config"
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

// Backend es todo lo que la TUI necesita del sistema.
type Backend interface {
	IsDemo() bool
	InstalledPrograms() ([]inventory.Program, error)
	AppxPackages() ([]inventory.Appx, error)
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

	Apply(t config.Target, dryRun bool, onLine func(logx.Entry)) ApplyResult
	Unblock(t config.Target, onLine func(logx.Entry)) []string

	ServiceStatus() string
	ServiceAction(action string) (string, error) // install, start, stop, uninstall, purge
	NotifyService() error
	LogTail(n int) ([]string, error)
	BlockedTail(n int) ([]string, error)
}
