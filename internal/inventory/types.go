// Package inventory lista lo que hay en el equipo: programas instalados
// (registro Uninstall), paquetes de la Store y procesos en ejecución
// agrupados. Los tipos son puros; la recolección está en *_windows.go.
package inventory

import (
	"sort"
	"strings"

	"appguard/internal/config"
)

// Program es una entrada de "Programas instalados".
type Program struct {
	Entry           config.UninstallEntry
	DisplayName     string
	Publisher       string
	Version         string
	InstallLocation string
	DisplayIcon     string
	Scope           string // "Equipo", "Equipo (32 bits)" o "Usuario X"
	Hidden          bool   // SystemComponent=1: no aparece en Configuración
	SizeKB          uint64
}

// Appx es un paquete de la Store / MSIX.
type Appx struct {
	Name              string `json:"Name"`
	PackageFullName   string `json:"PackageFullName"`
	PackageFamilyName string `json:"PackageFamilyName"`
	InstallLocation   string `json:"InstallLocation"`
	Publisher         string `json:"Publisher"`
	Version           string `json:"Version"`
	SignatureKind     string `json:"SignatureKind"`
	NonRemovable      bool   `json:"NonRemovable"`
	Provisioned       bool   `json:"-"`
}

// ProcGroup agrupa los procesos en ejecución con el mismo ejecutable.
type ProcGroup struct {
	Name    string
	Path    string
	Company string
	Product string
	Desc    string
	Cmdline string // de una de las instancias
	PIDs    []uint32
}

// Count devuelve el número de instancias.
func (g ProcGroup) Count() int { return len(g.PIDs) }

// Key identifica el grupo (ruta o nombre).
func (g ProcGroup) Key() string {
	if g.Path != "" {
		return strings.ToLower(g.Path)
	}
	return strings.ToLower(g.Name)
}

// SortPrograms ordena por nombre.
func SortPrograms(ps []Program) {
	sort.SliceStable(ps, func(i, j int) bool {
		return strings.ToLower(ps[i].DisplayName) < strings.ToLower(ps[j].DisplayName)
	})
}

// SortGroups ordena por nombre de ejecutable.
func SortGroups(gs []ProcGroup) {
	sort.SliceStable(gs, func(i, j int) bool {
		a, b := strings.ToLower(gs[i].Name), strings.ToLower(gs[j].Name)
		if a != b {
			return a < b
		}
		return gs[i].Path < gs[j].Path
	})
}
