//go:build windows

package uninstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"appguard/internal/config"
	"appguard/internal/safety"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// OfficialTimeout es el tiempo máximo para un desinstalador oficial.
const OfficialTimeout = 3 * time.Minute

// RunOfficial ejecuta el desinstalador oficial en modo silencioso dentro de
// un Job Object (se mata entero si se cuelga). Devuelve la línea ejecutada.
func RunOfficial(e config.UninstallEntry) (string, error) {
	hint := ""
	exe, _ := SplitCommandLine(e.UninstallString)
	if exe != "" && wpath.IsAbs(exe) {
		if !winutil.PathExists(exe) {
			return "", fmt.Errorf("el desinstalador %q ya no existe", exe)
		}
		hint = winutil.FileHint(exe)
	}
	cmd, typ, err := SilentCommand(e, hint)
	if err != nil {
		return "", err
	}
	timeout := OfficialTimeout
	if typ == TypeUnknown || typ == TypeInstallShield {
		timeout = 90 * time.Second
	}
	code, err := winutil.RunInJob(cmd, timeout)
	if err != nil {
		return cmd, err
	}
	switch code {
	case 0, 1605, 1614, 3010, 1641: // OK, ya no instalado, reinicio necesario
		return cmd, nil
	}
	return cmd, fmt.Errorf("el desinstalador (%s) terminó con código %d", typ, code)
}

// RemoveAppx desinstala un paquete de la Store para todos los usuarios y lo
// quita de la imagen (aprovisionado). Devuelve si sigue presente.
func RemoveAppx(name string) (stillPresent bool, err error) {
	if err := safety.CheckAppx(name); err != nil {
		return false, err
	}
	script := fmt.Sprintf(`$n='%s';`+
		`Get-AppxPackage -AllUsers -Name $n | ForEach-Object { try { Remove-AppxPackage -Package $_.PackageFullName -AllUsers -ErrorAction Stop } catch { Remove-AppxPackage -Package $_.PackageFullName -ErrorAction SilentlyContinue } };`+
		`Get-AppxProvisionedPackage -Online | Where-Object { $_.DisplayName -eq $n } | ForEach-Object { Remove-AppxProvisionedPackage -Online -PackageName $_.PackageName -AllUsers -ErrorAction SilentlyContinue | Out-Null };`+
		`if (Get-AppxPackage -AllUsers -Name $n) { 'QUEDA' } else { 'OK' }`, name)
	out, err := winutil.PowerShell(5*time.Minute, script)
	if err != nil {
		return true, err
	}
	return strings.Contains(out, "QUEDA"), nil
}

// AppxInfo devuelve el PackageFamilyName si el paquete está instalado.
func AppxInfo(name string) (family string, present bool) {
	if safety.CheckAppx(name) != nil {
		return "", false
	}
	out, err := winutil.PowerShell(60*time.Second, fmt.Sprintf(
		`Get-AppxPackage -AllUsers -Name '%s' | Select-Object -First 1 -ExpandProperty PackageFamilyName`, name))
	if err != nil {
		return "", false
	}
	family = strings.TrimSpace(out)
	return family, family != ""
}

// BackupKey exporta la clave a dir antes de borrarla.
func BackupKey(key, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := strings.NewReplacer(`\`, "_", "/", "_", ":", "_", "{", "", "}", "", " ", "_").Replace(key)
	if len(name) > 150 {
		name = name[len(name)-150:]
	}
	file := filepath.Join(dir, name+".reg")
	return file, winutil.ExportKey(key, file)
}

// ShortcutDirs devuelve las carpetas donde buscar accesos directos.
func ShortcutDirs(roots safety.Roots) (recursive, flat []string) {
	recursive = []string{wpath.Join(roots.ProgramData, `Microsoft\Windows\Start Menu\Programs`)}
	flat = []string{wpath.Join(roots.UsersDir, `Public\Desktop`)}
	for _, p := range roots.Profiles {
		recursive = append(recursive, wpath.Join(p, `AppData\Roaming\Microsoft\Windows\Start Menu\Programs`))
		flat = append(flat, wpath.Join(p, "Desktop"), wpath.Join(p, `OneDrive\Desktop`),
			wpath.Join(p, `AppData\Roaming\Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar`))
	}
	return
}

// FindShortcuts busca .lnk/.url que apunten a alguna de las rutas.
func FindShortcuts(roots safety.Roots, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	rec, flat := ShortcutDirs(roots)
	var out []string
	check := func(p string) {
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".lnk" && ext != ".url" {
			return
		}
		st, err := os.Stat(p)
		if err != nil || st.Size() > 1<<20 {
			return
		}
		b, err := os.ReadFile(p)
		if err == nil && ShortcutReferences(b, paths) {
			out = append(out, p)
		}
	}
	for _, d := range rec {
		_ = filepath.Walk(d, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				check(p)
			}
			return nil
		})
	}
	for _, d := range flat {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if !e.IsDir() {
				check(filepath.Join(d, e.Name()))
			}
		}
	}
	return out
}

// EmptyStartMenuFolders devuelve carpetas del menú Inicio vacías cuyo nombre
// coincide con el de la app (quedan tras borrar los accesos directos).
func EmptyStartMenuFolders(roots safety.Roots, names []string) []string {
	rec, _ := ShortcutDirs(roots)
	var out []string
	for _, d := range rec {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			for _, n := range names {
				if len(n) >= 3 && strings.EqualFold(e.Name(), n) {
					p := filepath.Join(d, e.Name())
					if sub, _ := os.ReadDir(p); len(sub) == 0 {
						out = append(out, p)
					}
				}
			}
		}
	}
	return out
}

// MSIRemnantKeys devuelve las claves de Windows Installer de un producto.
func MSIRemnantKeys(productCode string, userSIDs []string) []string {
	packed, err := PackGUID(productCode)
	if err != nil {
		return nil
	}
	code := strings.ToUpper(productCode)
	if !strings.HasPrefix(code, "{") {
		code = "{" + code + "}"
	}
	keys := []string{
		`HKLM\SOFTWARE\Classes\Installer\Products\` + packed,
		`HKLM\SOFTWARE\Classes\Installer\Features\` + packed,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Installer\UserData\S-1-5-18\Products\` + packed,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + code,
		`HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\` + code,
	}
	for _, sid := range userSIDs {
		keys = append(keys,
			`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Installer\UserData\`+sid+`\Products\`+packed,
			`HKU\`+sid+`\SOFTWARE\Microsoft\Installer\Products\`+packed,
			`HKU\`+sid+`\SOFTWARE\Microsoft\Installer\Features\`+packed)
	}
	// UpgradeCodes: el producto aparece como valor dentro de cada UpgradeCode.
	for _, uc := range winutil.SubKeys(`HKLM\SOFTWARE\Classes\Installer\UpgradeCodes`) {
		k := `HKLM\SOFTWARE\Classes\Installer\UpgradeCodes\` + uc
		vals := winutil.Values(k)
		if _, ok := vals[packed]; ok && len(winutil.SubKeys(k)) == 0 {
			if h, err := winutil.OpenRead(k); err == nil {
				names, _ := h.ReadValueNames(-1)
				h.Close()
				if len(names) == 1 {
					keys = append(keys, k)
				}
			}
		}
	}
	var out []string
	for _, k := range keys {
		if winutil.KeyExists(k) {
			out = append(out, k)
		}
	}
	return out
}
