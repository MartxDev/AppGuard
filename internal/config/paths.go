package config

import (
	"os"

	"appguard/internal/wpath"
)

// Nombres fijos.
const (
	ServiceName        = "AppGuard"
	ServiceDisplayName = "AppGuard - bloqueador de apps intrusivas"
	ServiceDescription = "Vigila, finaliza, desinstala y bloquea las aplicaciones intrusivas configuradas con appguard.exe."
	ExeName            = "appguard.exe"
	TombstoneMarker    = ".appguard-tombstone"
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// DataDir es C:\ProgramData\AppGuard (config, estado, logs y copias).
func DataDir() string { return wpath.Join(envOr("ProgramData", `C:\ProgramData`), "AppGuard") }

// InstallDir es C:\Program Files\AppGuard (binario del servicio).
func InstallDir() string { return wpath.Join(envOr("ProgramFiles", `C:\Program Files`), "AppGuard") }

// InstalledExe es la ruta del ejecutable instalado.
func InstalledExe() string { return wpath.Join(InstallDir(), ExeName) }

// ConfigPath es la ruta de config.json.
func ConfigPath() string { return wpath.Join(DataDir(), "config.json") }

// StatePath es la ruta de state.json.
func StatePath() string { return wpath.Join(DataDir(), "state.json") }

// LogDir es la carpeta de logs.
func LogDir() string { return wpath.Join(DataDir(), "logs") }

// LogPath es el log principal.
func LogPath() string { return wpath.Join(LogDir(), "appguard.log") }

// BlockedLogPath es el registro de ejecuciones bloqueadas por IFEO.
func BlockedLogPath() string { return wpath.Join(LogDir(), "blocked.log") }

// EventsPath es el canal de eventos del servicio para los avisos.
func EventsPath() string { return wpath.Join(LogDir(), "events.jsonl") }

// BackupDir es la carpeta de copias de seguridad del registro.
func BackupDir() string { return wpath.Join(DataDir(), "backups") }

// ReportsDir guarda un informe de cada aplicación hecha desde la interfaz.
func ReportsDir() string { return wpath.Join(DataDir(), "reports") }

// UpdatesDir guarda las descargas de las actualizaciones.
func UpdatesDir() string { return wpath.Join(DataDir(), "updates") }

// UpdateStatusPath es el estado de las actualizaciones (última comprobación,
// versión disponible, instalación en curso).
func UpdateStatusPath() string { return wpath.Join(DataDir(), "update.json") }
