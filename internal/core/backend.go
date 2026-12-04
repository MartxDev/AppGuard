// Package core define lo que la interfaz gráfica necesita del
// sistema. Tiene una implementación real para Windows (internal/app) y otra de
// demostración que funciona en cualquier sistema sin tocar nada.
package core

import (
	"context"
	"fmt"
	"os"

	"appguard/internal/config"
	"appguard/internal/events"
	"appguard/internal/history"
	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/space"
)

// Proposal es un objetivo propuesto con avisos.
type Proposal struct {
	Target   config.Target
	Warnings []string
}

// ApplyResult resume una aplicación.
type ApplyResult struct {
	Killed, Removed, Pending, Errors, Remaining []string
	// Freed son los bytes liberados en las carpetas de la app (0 = sin medir).
	Freed int64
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

	// Reports devuelve los n informes más recientes de lo aplicado desde la
	// interfaz (qué se borró y cuánto espacio se liberó).
	Reports(n int) ([]history.Report, error)
	// Backups lista las copias .reg de las claves borradas, y RestoreBackup
	// las vuelve a importar (devuelve los errores de cada archivo).
	Backups() ([]history.Backup, error)
	RestoreBackup(b history.Backup) []string
	// ExportConfig guarda las apps vigiladas y los ajustes en path;
	// ImportConfig añade las apps de path (las del mismo id se sustituyen) y
	// devuelve las que no se pudieron importar por no ser seguras.
	ExportConfig(path string) error
	ImportConfig(path string) (added, replaced int, skipped []string, err error)

	// Volumes lista los discos con su espacio libre.
	Volumes() ([]space.Volume, error)
	// ScanSpace analiza qué se puede liberar en un disco (no borra nada).
	ScanSpace(ctx context.Context, opts space.ScanOptions, onProgress func(space.Progress)) (*space.Report, error)
	// CleanSpace ejecuta un plan de limpieza (dry = simular) y guarda un
	// informe; cada elemento se vuelve a validar antes de tocarlo.
	// onItem (puede ser nil) recibe el índice del elemento que empieza.
	CleanSpace(ctx context.Context, plan space.Plan, dry bool, onLine func(logx.Entry), onItem func(int)) space.Result
}

// BackupNames da el nombre de cada app por su id para las copias del
// registro, a partir de los informes y de la configuración.
func BackupNames(reports []history.Report, cfg *config.Config) func(string) string {
	m := map[string]string{}
	if cfg != nil {
		for _, t := range cfg.Targets {
			m[t.ID] = t.DisplayName
		}
	}
	for _, r := range reports {
		if _, ok := m[r.TargetID]; !ok && r.Name != "" {
			m[r.TargetID] = r.Name
		}
	}
	return func(id string) string { return m[id] }
}

// ReadImport lee y valida un config.json exportado: devuelve solo las apps
// que superan las salvaguardas y el nombre de las demás.
func ReadImport(path string, validate func(*config.Target) ([]error, []string)) (*config.Config, []string, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, nil, err
	}
	src, err := config.Load(path)
	if err != nil {
		return nil, nil, err
	}
	var ok []config.Target
	var skipped []string
	for _, t := range src.Targets {
		t := t
		if errs, _ := validate(&t); len(errs) > 0 {
			skipped = append(skipped, fmt.Sprintf("%s: %v", t.DisplayName, errs[0]))
			continue
		}
		ok = append(ok, t)
	}
	src.Targets = ok
	return src, skipped, nil
}
