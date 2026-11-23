//go:build windows

package inventory

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"appguard/internal/config"
	"appguard/internal/proc"
	"appguard/internal/rules"
	"appguard/internal/uninstall"
	"appguard/internal/winutil"
)

// UninstallRoots devuelve las claves Uninstall de la máquina (64 y 32 bits)
// y de cada usuario con sesión cargada, con su etiqueta de ámbito.
func UninstallRoots() [][2]string {
	out := [][2]string{
		{`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "Equipo"},
		{`HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`, "Equipo (32 bits)"},
	}
	for _, sid := range winutil.LoadedUserSIDs() {
		out = append(out, [2]string{`HKU\` + sid + `\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "Usuario " + winutil.UserName(sid)})
	}
	return out
}

// ReadUninstallEntry lee una entrada concreta.
func ReadUninstallEntry(key, scope string) (Program, bool) {
	h, err := winutil.OpenRead(key)
	if err != nil {
		return Program{}, false
	}
	defer h.Close()
	p := Program{
		DisplayName:     winutil.ReadString(h, "DisplayName"),
		Publisher:       winutil.ReadString(h, "Publisher"),
		Version:         winutil.ReadString(h, "DisplayVersion"),
		InstallLocation: winutil.ExpandEnv(winutil.ReadString(h, "InstallLocation")),
		DisplayIcon:     winutil.ExpandEnv(winutil.ReadString(h, "DisplayIcon")),
		Scope:           scope,
		Hidden:          winutil.ReadDWORD(h, "SystemComponent") == 1,
		SizeKB:          winutil.ReadDWORD(h, "EstimatedSize"),
	}
	p.Entry = config.UninstallEntry{
		Key:                  key,
		DisplayName:          p.DisplayName,
		UninstallString:      winutil.ExpandEnv(winutil.ReadString(h, "UninstallString")),
		QuietUninstallString: winutil.ExpandEnv(winutil.ReadString(h, "QuietUninstallString")),
		WindowsInstaller:     winutil.ReadDWORD(h, "WindowsInstaller") == 1,
		InstallLocation:      p.InstallLocation,
	}
	name := key[strings.LastIndexByte(key, '\\')+1:]
	if uninstall.IsGUID(name) {
		p.Entry.ProductCode = strings.ToUpper(name)
	} else if p.Entry.WindowsInstaller {
		p.Entry.ProductCode = uninstall.ExtractProductCode(p.Entry.UninstallString)
	}
	if p.DisplayName == "" {
		return p, false
	}
	return p, true
}

// InstalledPrograms lista los programas instalados. Se excluyen
// actualizaciones y parches, pero se incluyen los ocultos (SystemComponent),
// que es un truco habitual de las apps intrusivas.
func InstalledPrograms() []Program {
	var out []Program
	for _, r := range UninstallRoots() {
		for _, sub := range winutil.SubKeys(r[0]) {
			key := r[0] + `\` + sub
			p, ok := ReadUninstallEntry(key, r[1])
			if !ok {
				continue
			}
			h, err := winutil.OpenRead(key)
			if err == nil {
				parent := winutil.ReadString(h, "ParentKeyName")
				rt := strings.ToLower(winutil.ReadString(h, "ReleaseType"))
				h.Close()
				if parent != "" || strings.Contains(rt, "update") || strings.Contains(rt, "hotfix") {
					continue
				}
			}
			out = append(out, p)
		}
	}
	SortPrograms(out)
	return out
}

// AppxPackages lista los paquetes de la Store no pertenecientes al sistema
// para todos los usuarios, y marca los aprovisionados.
func AppxPackages() ([]Appx, error) {
	out, err := winutil.PowerShell(90*time.Second,
		`Get-AppxPackage -AllUsers | Where-Object { $_.SignatureKind -ne 'System' -and -not $_.IsFramework -and -not $_.IsResourcePackage } | `+
			`Select-Object Name,PackageFullName,PackageFamilyName,InstallLocation,Publisher,@{n='Version';e={[string]$_.Version}},@{n='SignatureKind';e={[string]$_.SignatureKind}},NonRemovable | ConvertTo-Json -Compress`)
	if err != nil {
		return nil, err
	}
	pkgs, err := parseAppxJSON(out)
	if err != nil {
		return nil, err
	}
	prov, _ := winutil.PowerShell(90*time.Second, `Get-AppxProvisionedPackage -Online | ForEach-Object { $_.DisplayName }`)
	provSet := map[string]bool{}
	for _, l := range strings.Split(prov, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			provSet[strings.ToLower(l)] = true
		}
	}
	seen := map[string]bool{}
	var res []Appx
	for _, p := range pkgs {
		if p.NonRemovable || seen[strings.ToLower(p.Name)] {
			continue
		}
		seen[strings.ToLower(p.Name)] = true
		p.Provisioned = provSet[strings.ToLower(p.Name)]
		res = append(res, p)
	}
	return res, nil
}

func parseAppxJSON(s string) ([]Appx, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "{") {
		var one Appx
		if err := json.Unmarshal([]byte(s), &one); err != nil {
			return nil, fmt.Errorf("respuesta de PowerShell no válida: %w", err)
		}
		return []Appx{one}, nil
	}
	var many []Appx
	if err := json.Unmarshal([]byte(s), &many); err != nil {
		return nil, fmt.Errorf("respuesta de PowerShell no válida: %w", err)
	}
	return many, nil
}

// ProcessGroups agrupa los procesos en ejecución por ejecutable.
func ProcessGroups() ([]ProcGroup, error) {
	all, err := proc.Snapshot()
	if err != nil {
		return nil, err
	}
	return groupProcs(all), nil
}

func groupProcs(all []*proc.Proc) []ProcGroup {
	idx := map[string]int{}
	var out []ProcGroup
	for _, p := range all {
		if p.PID <= 4 {
			continue
		}
		path := p.ExePath()
		g := ProcGroup{Name: p.Name, Path: path}
		k := g.Key()
		if i, ok := idx[k]; ok {
			out[i].PIDs = append(out[i].PIDs, p.PID)
			continue
		}
		g.Company, g.Product, g.Desc = p.Company(), p.Product(), p.Description()
		g.Cmdline = p.Cmdline()
		g.PIDs = []uint32{p.PID}
		idx[k] = len(out)
		out = append(out, g)
	}
	SortGroups(out)
	return out
}

// MatchingGroups devuelve los grupos de procesos que coinciden con las reglas.
func MatchingGroups(rs []config.ProcessRule) ([]ProcGroup, error) {
	all, err := proc.Snapshot()
	if err != nil {
		return nil, err
	}
	var hit []*proc.Proc
	for _, p := range all {
		if rules.MatchAny(rs, p) {
			hit = append(hit, p)
		}
	}
	return groupProcs(hit), nil
}
