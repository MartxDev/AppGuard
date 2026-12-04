// Comando appguard: interfaz, servicio y utilidades de línea de comandos.
package main

import (
	"fmt"
	"os"
	"strings"

	"appguard/internal/update"
)

var version = "dev"

const usage = `AppGuard %s — vigila, finaliza, desinstala a fondo y bloquea apps intrusivas.

Uso:
  appguard                         Abre la interfaz (pide permisos de administrador).
  appguard ui [--demo] [--page home|targets|block|uninstall|space|activity|settings]
                                   Igual; --demo usa datos simulados y no cambia nada.
  appguard setup [--quiet] [--no-desktop] [--no-tray]
                                   Instala AppGuard en Program Files (sin --quiet, con asistente).
  appguard uninstall-app [--quiet] [--keep-data]
                                   Desinstala AppGuard por completo (lo usa Windows).
  appguard tray                    Icono de la bandeja y avisos (se inicia con la sesión).
  appguard update [--check] [--pre]
                                   Busca la última versión en GitHub y la instala
                                   (--check solo comprueba; --pre incluye preliminares).
  appguard install                 Instala o actualiza el servicio y lo inicia.
  appguard uninstall [--purge]     Quita el servicio; --purge también quita bloqueos y datos.
  appguard start | stop | status   Controla el servicio.
  appguard list                    Lista las apps vigiladas.
  appguard apply [--dry-run] [id|nombre...]
                                   Aplica ahora a todas o a las indicadas (--dry-run simula).
  appguard unblock <id|nombre>     Quita los bloqueos y deja de vigilar esa app.
  appguard space [volumes]         Lista los discos y su espacio libre.
  appguard space scan [C:] [--full] [--json]
                                   Analiza qué se puede liberar (no borra nada).
  appguard space clean C: --safe [--dry-run]
                                   Limpia solo lo seguro (cachés, temporales…); --dry-run simula.
  appguard run [--console] [-v]    Ejecuta el vigilante (lo usa el servicio; --console para depurar).
  appguard version                 Muestra la versión.
`

func main() {
	update.SetCurrent(version)
	args := os.Args[1:]
	cmd := "ui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = strings.ToLower(args[0]), args[1:]
	}
	switch cmd {
	case "help", "-h", "--help", "/?", "version", "--version":
		attachConsole()
	}
	switch cmd {
	case "help", "-h", "--help", "/?":
		fmt.Printf(usage, version)
		return
	case "version", "--version":
		fmt.Println("AppGuard", version)
		return
	}
	os.Exit(run(cmd, args))
}

func hasFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if strings.EqualFold(a, n) {
				return true
			}
		}
	}
	return false
}

func positional(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}
