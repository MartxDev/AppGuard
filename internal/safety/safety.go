// Package safety contiene las salvaguardas que impiden que AppGuard borre o
// finalice algo del sistema por error. Es lógica pura y está cubierta por tests.
package safety

import (
	"fmt"
	"strings"

	"appguard/internal/config"
	"appguard/internal/rules"
	"appguard/internal/wpath"
)

// Roots son las rutas del sistema necesarias para validar borrados.
type Roots struct {
	SystemDrive     string   // C:\
	SystemRoot      string   // C:\Windows
	ProgramFiles    string   // C:\Program Files
	ProgramFilesX86 string   // C:\Program Files (x86)
	ProgramData     string   // C:\ProgramData
	UsersDir        string   // C:\Users
	Profiles        []string // C:\Users\ana, ...
	AppGuardDirs    []string // carpetas propias (nunca se borran)
}

// DefaultRoots devuelve las rutas estándar de una instalación en C:.
func DefaultRoots() Roots {
	return Roots{
		SystemDrive:     `C:\`,
		SystemRoot:      `C:\Windows`,
		ProgramFiles:    `C:\Program Files`,
		ProgramFilesX86: `C:\Program Files (x86)`,
		ProgramData:     `C:\ProgramData`,
		UsersDir:        `C:\Users`,
		AppGuardDirs:    []string{`C:\Program Files\AppGuard`, `C:\ProgramData\AppGuard`},
	}
}

// profileSubdirs son carpetas de cada perfil que nunca se borran enteras.
var profileSubdirs = []string{
	`AppData`, `AppData\Local`, `AppData\Roaming`, `AppData\LocalLow`,
	`AppData\Local\Programs`, `AppData\Local\Temp`, `AppData\Local\Microsoft`,
	`AppData\Roaming\Microsoft`, `AppData\Local\Packages`,
	`AppData\Roaming\Microsoft\Windows\Start Menu`,
	`AppData\Roaming\Microsoft\Windows\Start Menu\Programs`,
	`AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup`,
	`Desktop`, `Documents`, `Downloads`, `Pictures`, `Music`, `Videos`,
	`Favorites`, `OneDrive`, `Saved Games`, `Contacts`, `Links`, `Searches`,
}

// msProtected son subcarpetas de ...\Microsoft que nunca se tocan.
var msProtected = map[string]bool{
	"windows": true, "credentials": true, "protect": true, "crypto": true,
	"vault": true, "systemcertificates": true, "windowsapps": true,
	"edge": true, "internet explorer": true, "spelling": true,
	"inputmethod": true, "windows defender": true, "windows security health": true,
	"diagnosis": true, "network": true, "wwansvc": true, "provisioning": true,
	"device stage": true, "event viewer": true, "search": true,
	"windows defender advanced threat protection": true, "settings": true,
}

func (r Roots) protectedDirs() []string {
	d := []string{
		r.SystemDrive, r.SystemRoot, r.ProgramFiles, r.ProgramFilesX86, r.ProgramData,
		r.UsersDir,
		wpath.Join(r.ProgramFiles, "Common Files"),
		wpath.Join(r.ProgramFilesX86, "Common Files"),
		wpath.Join(r.ProgramData, "Microsoft"),
		wpath.Join(r.ProgramData, `Microsoft\Windows`),
		wpath.Join(r.ProgramData, `Microsoft\Windows\Start Menu`),
		wpath.Join(r.ProgramData, `Microsoft\Windows\Start Menu\Programs`),
		wpath.Join(r.ProgramData, `Microsoft\Windows\Start Menu\Programs\Startup`),
		wpath.Join(r.ProgramData, "Package Cache"),
		wpath.Join(r.SystemDrive, "Recovery"), wpath.Join(r.SystemDrive, "$Recycle.Bin"),
		wpath.Join(r.SystemDrive, "System Volume Information"), wpath.Join(r.SystemDrive, "Boot"),
		wpath.Join(r.SystemDrive, "PerfLogs"), wpath.Join(r.SystemDrive, "Windows.old"),
	}
	profiles := append([]string{}, r.Profiles...)
	profiles = append(profiles, wpath.Join(r.UsersDir, "Public"), wpath.Join(r.UsersDir, "Default"),
		wpath.Join(r.UsersDir, "All Users"), wpath.Join(r.UsersDir, "Default User"))
	for _, p := range profiles {
		d = append(d, p)
		for _, s := range profileSubdirs {
			d = append(d, wpath.Join(p, s))
		}
	}
	d = append(d, r.AppGuardDirs...)
	var out []string
	for _, x := range d {
		if x != "" {
			out = append(out, wpath.Norm(x))
		}
	}
	return out
}

// CheckDeletePath devuelve un error si borrar p (archivo o carpeta) es peligroso.
func CheckDeletePath(p string, r Roots) error {
	n := wpath.Norm(p)
	if !wpath.IsAbs(n) {
		return fmt.Errorf("ruta no absoluta: %q", p)
	}
	if len(wpath.Split(n)) < 2 {
		return fmt.Errorf("no se borra la raíz de una unidad: %q", p)
	}
	if r.SystemRoot != "" && wpath.HasPrefix(n, r.SystemRoot) {
		return fmt.Errorf("ruta dentro de Windows: %q", p)
	}
	for _, g := range r.AppGuardDirs {
		if g != "" && wpath.HasPrefix(n, g) {
			return fmt.Errorf("ruta de AppGuard: %q", p)
		}
	}
	for _, d := range r.protectedDirs() {
		if wpath.HasPrefix(d, n) { // n es igual o antecesor de una carpeta protegida
			return fmt.Errorf("carpeta protegida del sistema: %q", p)
		}
	}
	for _, pf := range []string{r.ProgramFiles, r.ProgramFilesX86} {
		if rel, ok := wpath.Rel(n, pf); ok && rel != "" {
			first := strings.ToLower(wpath.Split(rel)[0])
			if strings.HasPrefix(first, "windows") || first == "modifiablewindowsapps" ||
				first == "internet explorer" || first == "microsoft update health tools" {
				return fmt.Errorf("carpeta de Windows en Program Files: %q", p)
			}
			if first == "common files" {
				parts := wpath.Split(rel)
				if len(parts) >= 2 && strings.EqualFold(parts[1], "microsoft shared") {
					return fmt.Errorf("carpeta compartida de Microsoft: %q", p)
				}
			}
		}
	}
	// ...\Microsoft\<X>: solo se permiten carpetas no protegidas, y dentro de
	// ...\Microsoft\Windows únicamente accesos directos del menú Inicio.
	msRoots := []string{wpath.Join(r.ProgramData, "Microsoft")}
	profiles := append([]string{}, r.Profiles...)
	profiles = append(profiles, wpath.Join(r.UsersDir, "Public"), wpath.Join(r.UsersDir, "Default"))
	for _, pr := range profiles {
		msRoots = append(msRoots, wpath.Join(pr, `AppData\Local\Microsoft`), wpath.Join(pr, `AppData\Roaming\Microsoft`))
	}
	for _, m := range msRoots {
		rel, ok := wpath.Rel(n, m)
		if !ok || rel == "" {
			continue
		}
		parts := wpath.Split(rel)
		first := strings.ToLower(parts[0])
		if first == "windows" {
			if len(parts) >= 4 && strings.EqualFold(parts[1], "Start Menu") && strings.EqualFold(parts[2], "Programs") {
				continue
			}
			return fmt.Errorf("carpeta de Windows protegida: %q", p)
		}
		if msProtected[first] {
			return fmt.Errorf("carpeta de Microsoft protegida: %q", p)
		}
	}
	// Paquetes de la Store: se quitan con PowerShell, no borrando carpetas.
	for _, pr := range profiles {
		if wpath.IsStrictlyInside(n, wpath.Join(pr, `AppData\Local\Packages`)) {
			parts := wpath.Split(n)
			if strings.HasPrefix(strings.ToLower(parts[len(parts)-1]), "microsoft.") && len(parts) == len(wpath.Split(pr))+4 {
				return fmt.Errorf("datos de un paquete de Microsoft: %q", p)
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Procesos

// CriticalProcesses son procesos que nunca deben finalizarse.
var CriticalProcesses = []string{
	"system", "idle", "registry", "memory compression", "secure system",
	"smss.exe", "csrss.exe", "wininit.exe", "winlogon.exe", "services.exe",
	"lsass.exe", "lsaiso.exe", "svchost.exe", "explorer.exe", "dwm.exe",
	"fontdrvhost.exe", "sihost.exe", "taskhostw.exe", "ctfmon.exe", "conhost.exe",
	"runtimebroker.exe", "searchhost.exe", "searchindexer.exe", "searchapp.exe",
	"startmenuexperiencehost.exe", "shellexperiencehost.exe", "textinputhost.exe",
	"audiodg.exe", "spoolsv.exe", "msmpeng.exe", "nissrv.exe", "mpdefendercoreservice.exe",
	"securityhealthservice.exe", "securityhealthsystray.exe", "smartscreen.exe",
	"wudfhost.exe", "dashost.exe", "dllhost.exe", "wmiprvse.exe", "trustedinstaller.exe",
	"tiworker.exe", "msiexec.exe", "lockapp.exe", "logonui.exe", "userinit.exe",
	"applicationframehost.exe", "systemsettings.exe", "wlanext.exe", "unsecapp.exe",
	"sgrmbroker.exe", "mousocoreworker.exe", "usocoreworker.exe", "wermgr.exe",
	"appguard.exe",
}

// GenericNames son ejecutables genéricos (hosts, intérpretes, instaladores y
// navegadores) que solo se pueden usar acotados por ruta, empresa o cmdline.
var GenericNames = []string{
	"rundll32.exe", "regsvr32.exe", "powershell.exe", "pwsh.exe", "cmd.exe",
	"wscript.exe", "cscript.exe", "mshta.exe", "java.exe", "javaw.exe",
	"python.exe", "pythonw.exe", "node.exe", "electron.exe", "setup.exe",
	"install.exe", "installer.exe", "update.exe", "updater.exe", "uninstall.exe",
	"uninst.exe", "unins000.exe", "launcher.exe", "helper.exe", "service.exe",
	"app.exe", "main.exe", "run.exe", "start.exe", "client.exe", "agent.exe",
	"chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe",
	"msedgewebview2.exe", "werfault.exe", "schtasks.exe", "reg.exe", "sc.exe",
	"taskkill.exe", "notepad.exe", "taskmgr.exe", "regedit.exe", "mmc.exe",
	"control.exe", "calc.exe", "mspaint.exe", "winword.exe", "excel.exe",
	"outlook.exe", "teams.exe", "onedrive.exe", "steam.exe", "code.exe",
	"vssvc.exe", "consent.exe", "bitsadmin.exe", "curl.exe", "wsl.exe",
	// Componentes compartidos que traen muchas apps (bloquearlos por nombre
	// afectaría a otras aplicaciones).
	"crashpad_handler.exe", "notification_helper.exe", "elevation_service.exe",
	"chrome_proxy.exe", "chrome_pwa_launcher.exe", "squirrel.exe", "elevate.exe",
	"vc_redist.x64.exe", "vc_redist.x86.exe", "vcredist_x64.exe", "vcredist_x86.exe",
	"dxsetup.exe", "7z.exe", "7za.exe", "ffmpeg.exe", "aria2c.exe", "wget.exe",
	"git.exe", "nssm.exe", "winpty-agent.exe", "cefsharp.browsersubprocess.exe",
	"qtwebengineprocess.exe", "maintenancetool.exe", "crashreporter.exe",
	"crashhandler.exe", "bugreport.exe", "dotnet.exe", "javaws.exe", "php.exe",
	"ruby.exe", "perl.exe", "autoit3.exe", "nw.exe", "unins001.exe", "setup64.exe",
	"install64.exe", "autoupdate.exe", "updatechecker.exe",
}

// Browsers son navegadores: no se finalizan como "hijos" de un objetivo.
var Browsers = []string{"chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe", "iexplore.exe", "vivaldi.exe"}

func inList(list []string, name string) bool {
	for _, x := range list {
		if strings.EqualFold(x, name) {
			return true
		}
	}
	return false
}

// IsCritical indica si el nombre corresponde a un proceso crítico.
func IsCritical(name string) bool { return inList(CriticalProcesses, name) }

// IsGeneric indica si el nombre es genérico.
func IsGeneric(name string) bool { return inList(GenericNames, name) }

// IsBrowser indica si el nombre es un navegador.
func IsBrowser(name string) bool { return inList(Browsers, name) }

// CanBlockExe indica si se puede bloquear un exe por nombre con IFEO (que
// afecta a TODOS los exe con ese nombre en el equipo).
func CanBlockExe(name string) error {
	name = strings.TrimSpace(name)
	if wpath.Ext(name) != ".exe" || strings.ContainsAny(name, `\/*?`) {
		return fmt.Errorf("%q no es un nombre de .exe válido", name)
	}
	if len(name) < 6 {
		return fmt.Errorf("%q es demasiado corto para bloquearlo por nombre", name)
	}
	if IsCritical(name) || IsGeneric(name) || IsBrowser(name) {
		return fmt.Errorf("%q es un nombre genérico o del sistema; no se bloquea con IFEO", name)
	}
	return nil
}

// criticalViews simula procesos críticos para comprobar que una regla no los cubre.
func criticalViews(r Roots) []rules.ProcView {
	sys32 := wpath.Join(r.SystemRoot, "System32")
	var out []rules.ProcView
	for _, n := range CriticalProcesses {
		if !strings.HasSuffix(n, ".exe") {
			continue
		}
		path := wpath.Join(sys32, n)
		if n == "explorer.exe" {
			path = wpath.Join(r.SystemRoot, n)
		}
		if n == "appguard.exe" {
			path = wpath.Join(r.ProgramFiles, `AppGuard\appguard.exe`)
		}
		out = append(out, rules.Static{
			Name: n, Path: path, Comp: "Microsoft Corporation",
			Prod: "Microsoft® Windows® Operating System", Cmd: path,
		})
	}
	return out
}

// commonSegments son palabras de ruta que no identifican a ninguna app.
var commonSegments = map[string]bool{
	"c:": true, "d:": true, "program files": true, "program files (x86)": true,
	"programdata": true, "users": true, "appdata": true, "local": true,
	"roaming": true, "locallow": true, "programs": true, "windows": true,
	"system32": true, "syswow64": true, "temp": true, "tmp": true, "bin": true,
	"microsoft": true, "common files": true, "public": true, "desktop": true,
	"documents": true, "downloads": true, "exe": true, ".exe": true, "app": true,
	"apps": true, "packages": true, "windowsapps": true, "x64": true, "x86": true,
}

// literalLen cuenta caracteres significativos (sin comodines ni ".exe").
func literalLen(s string) int {
	s = strings.ToLower(s)
	s = strings.TrimSuffix(s, ".exe")
	n := 0
	for _, r := range s {
		if r != '*' && r != '?' && r != '.' && r != '\\' && r != ' ' {
			n++
		}
	}
	return n
}

func hasSpecificSegment(pattern string) bool {
	f := func(r rune) bool { return r == '\\' || r == '/' || r == '*' || r == '?' }
	for _, seg := range strings.FieldsFunc(pattern, f) {
		s := strings.ToLower(strings.TrimSpace(seg))
		if len(s) >= 3 && !commonSegments[s] {
			return true
		}
	}
	return false
}

// pathAnchoredOutsideWindows indica si el patrón de ruta empieza por una ruta
// absoluta concreta que no está en la carpeta de Windows.
func pathAnchoredOutsideWindows(pattern string, r Roots) bool {
	lit := pattern
	if i := strings.IndexAny(lit, "*?"); i >= 0 {
		lit = lit[:i]
	}
	if !wpath.IsAbs(lit) || len(wpath.Split(lit)) < 2 {
		return false
	}
	return !wpath.HasPrefix(lit, r.SystemRoot)
}

// ValidateRule comprueba que una regla de procesos es segura.
func ValidateRule(rule config.ProcessRule, r Roots) error {
	if rule.IsEmpty() {
		return fmt.Errorf("la regla no tiene ningún criterio")
	}
	name := strings.TrimSpace(rule.Name)
	path := strings.TrimSpace(rule.Path)
	company := strings.TrimSpace(rule.Company)
	product := strings.TrimSpace(rule.Product)
	cmd := strings.TrimSpace(rule.CmdlineContains)

	if path != "" {
		if !hasSpecificSegment(path) {
			return fmt.Errorf("la ruta %q es demasiado genérica; incluye la carpeta concreta de la app", path)
		}
		lit := path
		if i := strings.IndexAny(lit, "*?"); i >= 0 {
			lit = lit[:i]
		}
		if wpath.IsAbs(lit) && wpath.HasPrefix(lit, r.SystemRoot) {
			return fmt.Errorf("la ruta %q está dentro de Windows", path)
		}
	}
	if name != "" && rules.HasWildcard(name) && literalLen(name) < 3 {
		return fmt.Errorf("el patrón de nombre %q es demasiado amplio", name)
	}
	if company != "" && literalLen(company) < 4 {
		return fmt.Errorf("la empresa %q es demasiado corta", company)
	}
	if product != "" && literalLen(product) < 4 {
		return fmt.Errorf("el producto %q es demasiado corto", product)
	}
	if cmd != "" && len([]rune(cmd)) < 5 {
		return fmt.Errorf("el texto de línea de comandos %q es demasiado corto", cmd)
	}
	onlyVendor := name == "" && path == "" && cmd == ""
	if onlyVendor && (rules.ContainsFold(company, "microsoft") || rules.ContainsFold(product, "windows")) {
		return fmt.Errorf("no se puede filtrar solo por empresa/producto de Microsoft o Windows")
	}
	if name != "" && !rules.HasWildcard(name) && IsGeneric(name) &&
		path == "" && company == "" && product == "" && cmd == "" {
		return fmt.Errorf("%q es un ejecutable genérico; acótalo con ruta, empresa o línea de comandos", name)
	}
	if name != "" && rules.HasWildcard(name) && path == "" && company == "" && product == "" && cmd == "" {
		for _, g := range GenericNames {
			if rules.MatchName(name, g) {
				return fmt.Errorf("el patrón %q también cubre el ejecutable genérico %q; acótalo", name, g)
			}
		}
	}
	// Prueba final: la regla no puede coincidir con procesos críticos.
	for _, v := range criticalViews(r) {
		if rules.Match(rule, v) {
			if path != "" && pathAnchoredOutsideWindows(path, r) && v.ExeName() != "appguard.exe" {
				continue
			}
			return fmt.Errorf("la regla coincidiría con el proceso del sistema %q", v.ExeName())
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Registro

func splitKey(k string) (root string, parts []string, err error) {
	k = strings.Trim(strings.ReplaceAll(k, "/", `\`), `\ `)
	segs := strings.Split(k, `\`)
	var clean []string
	for _, s := range segs {
		if s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return "", nil, fmt.Errorf("clave vacía")
	}
	switch strings.ToUpper(clean[0]) {
	case "HKLM", "HKEY_LOCAL_MACHINE":
		return "HKLM", clean[1:], nil
	case "HKCU", "HKEY_CURRENT_USER":
		return "HKU", clean[1:], nil
	case "HKU", "HKEY_USERS":
		if len(clean) < 2 {
			return "", nil, fmt.Errorf("clave HKU sin SID")
		}
		sid := strings.ToUpper(clean[1])
		if sid == "*" || strings.HasPrefix(sid, "S-1-5-21-") || strings.HasPrefix(sid, "S-1-12-1-") ||
			sid == ".DEFAULT" || sid == "S-1-5-18" {
			if strings.HasSuffix(sid, "_CLASSES") {
				return "", nil, fmt.Errorf("no se tocan las clases de usuario")
			}
			return "HKU", clean[2:], nil
		}
		return "", nil, fmt.Errorf("SID no admitido en %q", k)
	case "HKCR", "HKEY_CLASSES_ROOT":
		return "HKLM", append([]string{"SOFTWARE", "Classes"}, clean[1:]...), nil
	}
	return "", nil, fmt.Errorf("raíz de registro no admitida en %q", k)
}

func lowerAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = strings.ToLower(s)
	}
	return out
}

// allowedUnder lista subárboles sensibles en los que sí se puede borrar un
// nivel por debajo (la clave de la app concreta).
var allowedMicrosoftWindows = [][]string{
	{"windows", "currentversion", "uninstall"},
	{"windows", "currentversion", "app paths"},
	{"windows", "currentversion", "appx", "appxalluserstore", "deprovisioned"},
	{"windows nt", "currentversion", "image file execution options"},
	{"windows nt", "currentversion", "schedule", "taskcache", "tree"},
	{"windows nt", "currentversion", "schedule", "taskcache", "tasks"},
	{"windows nt", "currentversion", "schedule", "taskcache", "plain"},
	{"windows nt", "currentversion", "schedule", "taskcache", "logon"},
	{"windows nt", "currentversion", "schedule", "taskcache", "boot"},
	{"windows nt", "currentversion", "schedule", "taskcache", "maintenance"},
}

var protectedSoftwareTop = map[string]bool{
	"policies": true, "clients": true, "registeredapplications": true,
	"wow6432node": true, "odbc": true, "classes": true, "microsoft": true,
}

var protectedMicrosoft = map[string]bool{
	"windows": true, "windows nt": true, "cryptography": true, ".netframework": true,
	"net framework setup": true, "windows defender": true, "windows search": true,
	"active setup": true, "internet explorer": true, "edge": true, "edgeupdate": true,
	"policymanager": true, "rpc": true, "wbem": true, "com3": true, "ole": true,
	"systemcertificates": true, "security center": true, "ctf": true, "input": true,
	"speech": true, "msbuild": true, "wow64": true, "windows script host": true,
	"windowsupdate": true, "tracing": true, "sqmclient": true, "directx": true,
	"enterpriseresourcemanager": true, "provisioning": true, "windowsruntime": true,
	"appmodel": true, "wsman": true, "fax": true, "lsa": true, "ime": true,
	"mmc": true, "windows defender security center": true, "virtualdeviceserver": true,
	"shell": true, "dfrg": true, "tpm": true, "securitymanager": true,
}

func hasPrefixParts(parts, prefix []string) bool {
	if len(parts) < len(prefix) {
		return false
	}
	for i := range prefix {
		if parts[i] != prefix[i] {
			return false
		}
	}
	return true
}

func checkSoftware(sw []string, full string) error {
	if len(sw) == 0 {
		return fmt.Errorf("no se borra SOFTWARE: %q", full)
	}
	first := sw[0]
	switch first {
	case "microsoft":
		if len(sw) < 2 {
			return fmt.Errorf("no se borra SOFTWARE\\Microsoft: %q", full)
		}
		if sw[1] == "windows" || sw[1] == "windows nt" {
			for _, allow := range allowedMicrosoftWindows {
				pref := append([]string{"microsoft"}, allow...)
				if hasPrefixParts(sw, pref) && len(sw) > len(pref) {
					return nil
				}
			}
			if hasPrefixParts(sw, []string{"microsoft", "windows", "currentversion", "installer", "userdata"}) &&
				len(sw) >= 8 && sw[6] == "products" {
				return nil
			}
			return fmt.Errorf("clave de Windows protegida: %q", full)
		}
		if protectedMicrosoft[sw[1]] {
			return fmt.Errorf("clave de Microsoft protegida: %q", full)
		}
		return nil
	case "classes":
		if len(sw) >= 4 && sw[1] == "installer" &&
			(sw[2] == "products" || sw[2] == "features" || sw[2] == "upgradecodes" || sw[2] == "patches") {
			return nil
		}
		return fmt.Errorf("solo se borran entradas de Installer dentro de Classes: %q", full)
	}
	if protectedSoftwareTop[first] {
		return fmt.Errorf("clave protegida: %q", full)
	}
	if len(first) < 2 {
		return fmt.Errorf("nombre de clave demasiado corto: %q", full)
	}
	return nil
}

// CheckDeleteKey devuelve un error si borrar la clave de registro es peligroso.
func CheckDeleteKey(key string) error {
	root, parts, err := splitKey(key)
	if err != nil {
		return err
	}
	lp := lowerAll(parts)
	switch root {
	case "HKLM":
		if len(lp) < 2 {
			return fmt.Errorf("clave raíz protegida: %q", key)
		}
		switch lp[0] {
		case "system":
			if (lp[1] == "currentcontrolset" || strings.HasPrefix(lp[1], "controlset00")) &&
				len(lp) >= 4 && lp[2] == "services" {
				if IsProtectedService(parts[3]) {
					return fmt.Errorf("servicio del sistema protegido: %q", parts[3])
				}
				return nil
			}
			return fmt.Errorf("clave de SYSTEM protegida: %q", key)
		case "software":
			sw := lp[1:]
			if len(sw) > 0 && sw[0] == "wow6432node" {
				sw = sw[1:]
			}
			return checkSoftware(sw, key)
		}
		return fmt.Errorf("clave protegida: %q", key)
	case "HKU":
		if len(lp) < 2 || lp[0] != "software" {
			return fmt.Errorf("solo se borran claves SOFTWARE\\... del usuario: %q", key)
		}
		sw := lp[1:]
		if len(sw) > 0 && sw[0] == "wow6432node" {
			sw = sw[1:]
		}
		return checkSoftware(sw, key)
	}
	return fmt.Errorf("raíz no admitida: %q", key)
}

// IsRunKey indica si la clave es una de las de arranque automático.
func IsRunKey(key string) bool {
	_, parts, err := splitKey(key)
	if err != nil {
		return false
	}
	lp := lowerAll(parts)
	if len(lp) > 0 && lp[0] == "software" {
		lp = lp[1:]
	}
	if len(lp) > 0 && lp[0] == "wow6432node" {
		lp = lp[1:]
	}
	s := strings.Join(lp, `\`)
	switch s {
	case `microsoft\windows\currentversion\run`, `microsoft\windows\currentversion\runonce`,
		`microsoft\windows\currentversion\runonceex`, `microsoft\windows\currentversion\policies\explorer\run`,
		`microsoft\windows\currentversion\explorer\startupapproved\run`,
		`microsoft\windows\currentversion\explorer\startupapproved\run32`,
		`microsoft\windows\currentversion\explorer\startupapproved\startupfolder`:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Servicios, tareas y Appx

var protectedServices = []string{
	"appguard", "wuauserv", "windefend", "wdnissvc", "sense", "mpssvc", "bfe",
	"eventlog", "rpcss", "rpceptmapper", "dcomlaunch", "dhcp", "dnscache",
	"lanmanserver", "lanmanworkstation", "schedule", "w32time", "winmgmt",
	"cryptsvc", "trustedinstaller", "msiserver", "bits", "plugplay", "power",
	"profsvc", "samss", "lsm", "gpsvc", "nsi", "netlogon", "audiosrv",
	"audioendpointbuilder", "themes", "usermanager", "wscsvc", "securityhealthservice",
	"spooler", "termservice", "sens", "eventsystem", "appinfo", "appxsvc",
	"clipsvc", "staterepository", "coremessagingregistrar", "brokerinfrastructure",
	"systemeventsbroker", "timebrokersvc", "wlansvc", "netprofm", "nlasvc",
	"mpsdrv", "wdfilter", "wdboot", "wdnisdrv", "tcpip", "afd", "ndis", "disk",
	"volmgr", "ntfs", "fltmgr", "acpi", "pci", "storahci", "stornvme", "usoSvc",
	"waasmedicsvc", "installservice", "dmwappushservice", "diagtrack",
}

// IsProtectedService indica si el servicio es del sistema.
func IsProtectedService(name string) bool { return inList(protectedServices, name) }

// CheckService valida que un servicio se puede detener y borrar.
func CheckService(name, imagePath string, r Roots) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("servicio sin nombre")
	}
	if IsProtectedService(name) {
		return fmt.Errorf("servicio del sistema protegido: %q", name)
	}
	low := strings.ToLower(imagePath)
	if strings.Contains(low, "svchost.exe") {
		return fmt.Errorf("el servicio %q se ejecuta dentro de svchost (compartido con Windows)", name)
	}
	ip := strings.ToLower(wpath.Norm(strings.ReplaceAll(imagePath, `\SystemRoot\`, r.SystemRoot+`\`)))
	sys := strings.ToLower(wpath.Norm(r.SystemRoot))
	if strings.HasPrefix(ip, sys+`\`) || strings.HasPrefix(ip, `system32\`) || strings.HasPrefix(ip, `\??\`+sys) {
		if !strings.Contains(ip, `\drivers\`) && !strings.HasPrefix(ip, `system32\drivers\`) {
			return fmt.Errorf("el ejecutable del servicio %q está en Windows", name)
		}
	}
	return nil
}

// CheckTask valida que una tarea programada se puede borrar.
func CheckTask(path string) error {
	p := strings.TrimSpace(path)
	if p == "" || p == `\` {
		return fmt.Errorf("tarea vacía")
	}
	if !strings.HasPrefix(p, `\`) {
		p = `\` + p
	}
	if strings.HasPrefix(strings.ToLower(p), `\microsoft\`) {
		return fmt.Errorf("tarea de Windows protegida: %q", path)
	}
	return nil
}

var protectedAppxPrefixes = []string{
	"microsoft.windowsstore", "microsoft.desktopappinstaller", "microsoft.vclibs",
	"microsoft.net.", "microsoft.ui.xaml", "microsoft.windowsappruntime",
	"microsoft.sechealthui", "windows.", "microsoft.windows.", "microsoft.aad.",
	"microsoft.accountscontrol", "microsoft.lockapp", "microsoft.storepurchaseapp",
	"microsoft.services.store", "microsoft.directx", "microsoft.webexperience",
	"microsoft.applicationcompatibilityenhancements", "microsoft.winappruntime",
	"microsoftwindows.", "microsoft.asynctextservice", "microsoft.creddialoghost",
	"microsoft.ecapp", "microsoft.bioenrollment", "microsoft.webpimageextension",
	"microsoft.heifimageextension", "microsoft.vp9videoextensions", "microsoft.hevcvideoextension",
	"microsoft.av1videoextension", "microsoft.webmediaextensions", "microsoft.rawimageextension",
	"microsoftcorporationii.windowssubsystemforlinux",
}

// CheckAppx valida que un paquete Appx se puede quitar.
func CheckAppx(name string) error {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return fmt.Errorf("paquete vacío")
	}
	for _, c := range n {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return fmt.Errorf("nombre de paquete no válido: %q", name)
		}
	}
	for _, p := range protectedAppxPrefixes {
		if strings.HasPrefix(n, p) {
			return fmt.Errorf("paquete del sistema protegido: %q", name)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Objetivo completo

// ValidateTarget devuelve los problemas de un objetivo. Los errores impiden
// guardarlo; los avisos se muestran al usuario.
func ValidateTarget(t *config.Target, r Roots) (errs []error, warns []string) {
	if strings.TrimSpace(t.DisplayName) == "" {
		errs = append(errs, fmt.Errorf("el objetivo no tiene nombre"))
	}
	if len(t.ProcessRules) == 0 && len(t.Uninstall) == 0 && len(t.InstallDirs) == 0 && len(t.Appx) == 0 {
		errs = append(errs, fmt.Errorf("el objetivo no tiene ninguna regla, programa, carpeta ni paquete"))
	}
	for _, pr := range t.ProcessRules {
		if err := ValidateRule(pr, r); err != nil {
			errs = append(errs, err)
		}
	}
	if t.Action == config.ActionRemove {
		for _, d := range append(append([]string{}, t.InstallDirs...), t.ExtraPaths...) {
			if strings.Contains(d, "%") {
				continue // se valida tras expandirse por perfil
			}
			if err := CheckDeletePath(d, r); err != nil {
				errs = append(errs, err)
			}
		}
		for _, k := range t.RegistryKeys {
			if err := CheckDeleteKey(k); err != nil {
				errs = append(errs, err)
			}
		}
		for _, s := range t.ScheduledTasks {
			if err := CheckTask(s); err != nil {
				errs = append(errs, err)
			}
		}
		for _, a := range t.Appx {
			if err := CheckAppx(a.Name); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, s := range t.Services {
		if IsProtectedService(s) {
			errs = append(errs, fmt.Errorf("servicio del sistema protegido: %q", s))
		}
	}
	if t.BlockIFEO {
		for _, n := range t.IFEONames {
			if err := CanBlockExe(n); err != nil {
				warns = append(warns, err.Error()+" (se omitirá)")
			}
		}
	}
	return errs, warns
}
