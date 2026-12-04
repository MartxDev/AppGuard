//go:build windows

package space

import "appguard/internal/inventory"

// InstalledProgramDirs son las carpetas de los programas instalados.
func InstalledProgramDirs() []ProgramDir {
	var out []ProgramDir
	for _, p := range inventory.InstalledPrograms() {
		if p.InstallLocation != "" {
			out = append(out, ProgramDir{Dir: p.InstallLocation, Name: p.DisplayName})
		}
	}
	return out
}
