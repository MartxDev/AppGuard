//go:build windows

package discover

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"appguard/internal/block"
	"appguard/internal/config"
	"appguard/internal/inventory"
	"appguard/internal/persist"
	"appguard/internal/proc"
	"appguard/internal/rules"
	"appguard/internal/safety"
	"appguard/internal/uninstall"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// Env contiene el estado del sistema necesario para descubrir artefactos.
// Las listas caras (servicios, tareas, Run, programas) se cargan una vez.
type Env struct {
	Roots      safety.Roots
	Profiles   []string
	UserSIDs   []string
	Containers []string

	once     sync.Once
	services []persist.Service
	tasks    []persist.Task
	runs     []config.RunEntry
	programs []inventory.Program
}

// NewEnv lee las rutas del sistema y los perfiles.
func NewEnv() *Env {
	r := winutil.Roots()
	e := &Env{Roots: r, Profiles: r.Profiles, UserSIDs: winutil.LoadedUserSIDs()}
	e.Containers = Containers(r.SystemDrive, r.ProgramFiles, r.ProgramFilesX86, r.ProgramData, r.Profiles)
	return e
}

func (e *Env) load() {
	e.once.Do(func() {
		var wg sync.WaitGroup
		wg.Add(4)
		go func() { defer wg.Done(); e.services = persist.ListServices() }()
		go func() { defer wg.Done(); e.tasks = persist.ListTasks() }()
		go func() { defer wg.Done(); e.runs = persist.ListRunEntries() }()
		go func() { defer wg.Done(); e.programs = inventory.InstalledPrograms() }()
		wg.Wait()
	})
}

// Programs devuelve los programas instalados (cacheados en este Env).
func (e *Env) Programs() []inventory.Program { e.load(); return e.programs }

// ExpandPath expande variables de entorno y de perfil a rutas concretas.
func (e *Env) ExpandPath(p string) []string {
	var out []string
	for _, x := range ExpandProfilePath(p, e.Profiles) {
		out = append(out, wpath.Norm(winutil.ExpandEnv(x)))
	}
	return out
}

// ---------------------------------------------------------------------------
// Construcción de objetivos (para la TUI)

// Result es un objetivo propuesto con avisos para el usuario.
type Result struct {
	Target   config.Target
	Warnings []string
}

func (r *Result) warn(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

func newTarget(name, publisher string) config.Target {
	return config.Target{
		ID: config.NewID(name), DisplayName: name, Publisher: publisher, Enabled: true,
		Action: config.ActionRemove, BlockIFEO: true, Tombstone: true, CutPersistence: true,
		CreatedAt: time.Now(),
	}
}

// FromProgram propone un objetivo a partir de un programa instalado.
func FromProgram(p inventory.Program, env *Env) Result {
	res := Result{Target: newTarget(p.DisplayName, p.Publisher)}
	t := &res.Target
	t.Uninstall = []config.UninstallEntry{p.Entry}
	cn := CommonName(p.DisplayName)
	if len(cn) >= 4 && !strings.EqualFold(cn, p.DisplayName) {
		t.MatchDisplayName = cn + "*"
	} else {
		t.MatchDisplayName = p.DisplayName
	}
	var dirs []string
	if loc := wpath.Norm(p.InstallLocation); loc != "" {
		if err := safety.CheckDeletePath(loc, env.Roots); err == nil {
			dirs = append(dirs, loc)
		} else {
			res.warn("InstallLocation descartada: %v", err)
		}
	}
	if len(dirs) == 0 {
		for _, cand := range []string{p.DisplayIcon, p.Entry.UninstallString} {
			exe, _ := uninstall.SplitCommandLine(strings.SplitN(cand, ",", 2)[0])
			if !wpath.IsAbs(exe) || isSharedInstallerPath(exe, env.Roots) {
				continue
			}
			if d := InferInstallDir(exe, p.Publisher, p.DisplayName, env.Containers); d != "" && safety.CheckDeletePath(d, env.Roots) == nil {
				dirs = append(dirs, d)
				break
			}
		}
	}
	if len(dirs) == 0 && p.Entry.ProductCode == "" {
		res.warn("No se encontró la carpeta de instalación; se usará el desinstalador y la limpieza del registro.")
	}
	completeTarget(&res, env, dirs, nil, cn)
	return res
}

// isSharedInstallerPath indica rutas de cachés de instaladores (no son la app).
func isSharedInstallerPath(exe string, r safety.Roots) bool {
	low := strings.ToLower(exe)
	return wpath.HasPrefix(exe, r.SystemRoot) || strings.Contains(low, `\package cache\`) ||
		strings.Contains(low, `\installshield installation information\`) || strings.Contains(low, `\windows\installer\`)
}

// FromAppx propone un objetivo para un paquete de la Store.
func FromAppx(a inventory.Appx, env *Env) Result {
	res := Result{Target: newTarget(a.Name, a.Publisher)}
	t := &res.Target
	t.Appx = []config.AppxRef{{Name: a.Name, PackageFamilyName: a.PackageFamilyName}}
	t.ProcessRules = []config.ProcessRule{{Path: `*\WindowsApps\` + a.Name + `_*`}}
	t.BlockIFEO, t.Tombstone = false, false
	if err := safety.CheckAppx(a.Name); err != nil {
		res.warn("%v", err)
	}
	if err := safety.ValidateRule(t.ProcessRules[0], env.Roots); err != nil {
		res.warn("%v", err)
		t.ProcessRules = nil
	}
	return res
}

// FromProcesses propone un objetivo a partir de grupos de procesos en
// ejecución (útil cuando la app ya no aparece en "Programas instalados").
func FromProcesses(groups []inventory.ProcGroup, env *Env) Result {
	name, pub := "", ""
	for _, g := range groups {
		if name == "" {
			name = firstNonEmpty(g.Product, g.Desc, strings.TrimSuffix(g.Name, wpath.Ext(g.Name)))
		}
		if pub == "" {
			pub = g.Company
		}
	}
	if name == "" {
		name = "App intrusiva"
	}
	res := Result{Target: newTarget(name, pub)}
	t := &res.Target
	var dirs, names []string
	for _, g := range groups {
		switch {
		case safety.IsCritical(g.Name):
			res.warn("%s es un proceso crítico del sistema; se ignora.", g.Name)
		case safety.IsGeneric(g.Name):
			anchor := cmdlineAnchor(g.Cmdline, env)
			if anchor == "" {
				res.warn("%s es un ejecutable genérico y no se pudo acotar; usa el modo patrón con su línea de comandos.", g.Name)
				continue
			}
			t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Name: g.Name, CmdlineContains: anchor})
			dirs = append(dirs, anchor)
		case g.Path == "":
			t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Name: g.Name})
			names = append(names, g.Name)
			res.warn("No se pudo leer la ruta de %s; se usará solo el nombre.", g.Name)
		default:
			d := InferInstallDir(g.Path, g.Company, g.Product, env.Containers)
			if d != "" && safety.CheckDeletePath(d, env.Roots) == nil {
				dirs = append(dirs, d)
				t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Path: RulePatternForDir(d, env.Roots.UsersDir, env.Profiles)})
			} else {
				t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Path: g.Path})
			}
			if distinctive(g.Name) {
				t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Name: g.Name})
			}
			names = append(names, g.Name)
		}
	}
	dirs = uniqFold(dirs)
	if len(dirs) == 0 {
		t.Action = config.ActionKill
		t.Tombstone = false
	}
	matchUninstall(&res, env, dirs)
	completeTarget(&res, env, dirs, names, CommonName(name))
	return res
}

// FromRule propone un objetivo a partir de un patrón escrito por el usuario.
func FromRule(rule config.ProcessRule, name string, env *Env) (Result, error) {
	if err := safety.ValidateRule(rule, env.Roots); err != nil {
		return Result{}, err
	}
	groups, _ := inventory.MatchingGroups([]config.ProcessRule{rule})
	var res Result
	if len(groups) > 0 {
		res = FromProcesses(groups, env)
	} else {
		res = Result{Target: newTarget(firstNonEmpty(name, "App intrusiva"), "")}
		res.Target.Action = config.ActionKill
		res.Target.Tombstone = false
		res.warn("Ahora mismo no hay procesos que coincidan; se vigilará igualmente.")
		if lit := literalDir(rule.Path); lit != "" && safety.CheckDeletePath(lit, env.Roots) == nil {
			res.Target.Action = config.ActionRemove
			res.Target.Tombstone = true
			completeTarget(&res, env, []string{lit}, nil, CommonName(res.Target.DisplayName))
		}
	}
	if name != "" {
		res.Target.DisplayName = name
	}
	res.Target.ProcessRules = append([]config.ProcessRule{rule}, filterRules(res.Target.ProcessRules, rule)...)
	return res, nil
}

func filterRules(rs []config.ProcessRule, skip config.ProcessRule) []config.ProcessRule {
	var out []config.ProcessRule
	for _, r := range rs {
		if r != skip {
			out = append(out, r)
		}
	}
	return out
}

// literalDir extrae la carpeta fija de un patrón (C:\Program Files\Foo\* -> C:\Program Files\Foo).
func literalDir(pattern string) string {
	if pattern == "" {
		return ""
	}
	lit := pattern
	if i := strings.IndexAny(lit, "*?"); i >= 0 {
		lit = lit[:i]
		if !strings.HasSuffix(lit, `\`) {
			lit = wpath.Dir(lit)
		}
	}
	lit = wpath.Norm(lit)
	if !wpath.IsAbs(lit) {
		return ""
	}
	return lit
}

func distinctive(name string) bool {
	return safety.CanBlockExe(name) == nil && len(name) >= 8
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func uniqFold(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		k := wpath.Lower(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, wpath.Norm(s))
	}
	return out
}

// cmdlineAnchor busca en la línea de comandos de un ejecutable genérico
// (rundll32, powershell...) una ruta de la app fuera de Windows.
func cmdlineAnchor(cmd string, env *Env) string {
	if cmd == "" {
		return ""
	}
	fields := strings.FieldsFunc(cmd, func(r rune) bool { return r == '"' || r == ',' || r == ' ' })
	for _, f := range fields {
		if !wpath.IsAbs(f) || wpath.HasPrefix(f, env.Roots.SystemRoot) {
			continue
		}
		if d := InferInstallDir(f, "", "", env.Containers); d != "" && safety.CheckDeletePath(d, env.Roots) == nil {
			return d
		}
	}
	return ""
}

// matchUninstall busca entradas de "Programas instalados" de esas carpetas.
func matchUninstall(res *Result, env *Env, dirs []string) {
	if len(dirs) == 0 {
		return
	}
	for _, p := range env.Programs() {
		if programInDirs(p, dirs) {
			res.Target.Uninstall = append(res.Target.Uninstall, p.Entry)
			if res.Target.MatchDisplayName == "" {
				res.Target.MatchDisplayName = p.DisplayName
				res.Target.DisplayName = p.DisplayName
				if p.Publisher != "" {
					res.Target.Publisher = p.Publisher
				}
			}
		}
	}
	if len(res.Target.Uninstall) == 0 {
		res.warn("La app no figura en \"Programas instalados\": se hará limpieza forzada sin desinstalador.")
	}
}

func programInDirs(p inventory.Program, dirs []string) bool {
	cands := []string{p.InstallLocation}
	for _, c := range []string{p.DisplayIcon, p.Entry.UninstallString, p.Entry.QuietUninstallString} {
		exe, _ := uninstall.SplitCommandLine(strings.SplitN(c, ",", 2)[0])
		cands = append(cands, exe)
	}
	for _, c := range cands {
		if c == "" || !wpath.IsAbs(c) {
			continue
		}
		for _, d := range dirs {
			if wpath.HasPrefix(c, d) {
				return true
			}
		}
	}
	return false
}

// exesIn lista los .exe de una carpeta (máx. 4 niveles y 400 archivos).
func exesIn(dir string) []string {
	var out []string
	base := len(wpath.Split(dir))
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if len(wpath.Split(p))-base > 4 {
				return fs.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(p), ".exe") {
			out = append(out, p)
		}
		if len(out) >= 400 {
			return fs.SkipAll
		}
		return nil
	})
	return out
}

// completeTarget rellena carpetas extra, claves, servicios, tareas, Run,
// reglas e IFEO a partir de las carpetas y nombres de exe conocidos.
func completeTarget(res *Result, env *Env, dirs, names []string, commonName string) {
	t := &res.Target
	env.load()
	dirs = uniqFold(dirs)
	for _, d := range dirs {
		t.InstallDirs = append(t.InstallDirs, GeneralizeProfilePath(d, env.Profiles))
		hasRule := false
		pat := RulePatternForDir(d, env.Roots.UsersDir, env.Profiles)
		for _, r := range t.ProcessRules {
			if strings.EqualFold(r.Path, pat) || (r.Path != "" && rules.MatchPath(r.Path, d+`\x.exe`)) {
				hasRule = true
			}
		}
		if !hasRule {
			t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Path: pat})
		}
		for _, exe := range exesIn(d) {
			names = append(names, wpath.Base(exe))
		}
	}
	names = uniqFold(names)
	for _, n := range names {
		if safety.CanBlockExe(n) == nil {
			t.IFEONames = append(t.IFEONames, n)
		}
	}
	if len(t.IFEONames) > 40 {
		res.warn("La app tiene %d ejecutables; solo se bloquearán por nombre los 40 primeros.", len(t.IFEONames))
		t.IFEONames = t.IFEONames[:40]
	}
	// Carpetas homónimas en ProgramData y en cada perfil.
	cands := map[string]bool{}
	for _, d := range dirs {
		cands[wpath.Base(d)] = true
	}
	if len(commonName) >= 4 {
		cands[commonName] = true
	}
	for n := range cands {
		if len(n) < 4 || commonSegment(n) {
			continue
		}
		bases := []string{env.Roots.ProgramData, env.Roots.ProgramFiles, env.Roots.ProgramFilesX86}
		if t.Publisher != "" {
			pub := strings.Fields(t.Publisher)[0]
			bases = append(bases, wpath.Join(env.Roots.ProgramData, pub))
		}
		for _, b := range bases {
			addExtra(res, env, wpath.Join(b, n), dirs)
		}
		for _, prof := range env.Profiles {
			for _, sub := range []string{`AppData\Local`, `AppData\Roaming`, `AppData\LocalLow`, `AppData\Local\Programs`} {
				addExtra(res, env, wpath.Join(prof, sub, n), dirs)
				// Muchos fabricantes anidan sus datos: AppData\Local\<Fabricante>\<App>.
				if t.Publisher != "" {
					if pub := strings.Fields(t.Publisher)[0]; len(pub) >= 3 && !commonSegment(pub) {
						addExtra(res, env, wpath.Join(prof, sub, pub, n), dirs)
					}
				}
			}
		}
	}
	// Claves de registro de la app.
	var keyNames []string
	if len(commonName) >= 4 {
		keyNames = append(keyNames, commonName)
		if t.Publisher != "" {
			keyNames = append(keyNames, strings.Fields(t.Publisher)[0]+`\`+commonName, t.Publisher+`\`+commonName)
			if similar(t.Publisher, commonName) {
				keyNames = append(keyNames, t.Publisher)
			}
		}
	}
	// También SOFTWARE\<carpeta> cuando la app tiene su propia carpeta en la
	// raíz de Program Files o ProgramData (C:\Program Files\FooApp → FooApp);
	// si está anidada (Google\Chrome\Application) el nombre no es de la app.
	for _, d := range dirs {
		parent := wpath.Dir(d)
		if !wpath.Equal(parent, env.Roots.ProgramFiles) && !wpath.Equal(parent, env.Roots.ProgramFilesX86) &&
			!wpath.Equal(parent, env.Roots.ProgramData) {
			continue
		}
		if n := wpath.Base(d); len(n) >= 4 && !commonSegment(n) {
			keyNames = append(keyNames, n)
		}
	}
	for _, kn := range uniqFold(keyNames) {
		for _, root := range []string{`HKLM\SOFTWARE\`, `HKLM\SOFTWARE\WOW6432Node\`, `HKCU\Software\`} {
			k := root + kn
			if safety.CheckDeleteKey(k) != nil {
				continue
			}
			exists := false
			for _, ek := range winutil.ExpandUserKey(k) {
				if winutil.KeyExists(ek) {
					exists = true
				}
			}
			if exists {
				t.RegistryKeys = append(t.RegistryKeys, k)
			}
		}
	}
	// Servicios, tareas y Run que apuntan a la app.
	for _, s := range env.services {
		if (inDirs(s.File, dirs) || nameIn(wpath.Base(s.File), names) && !wpath.HasPrefix(s.File, env.Roots.SystemRoot)) &&
			safety.CheckService(s.Name, s.ImagePath, env.Roots) == nil {
			t.Services = append(t.Services, s.Name)
		}
	}
	for _, tk := range env.tasks {
		for _, c := range tk.Commands {
			if persist.References(c, dirs, names) && safety.CheckTask(tk.Path) == nil {
				t.ScheduledTasks = append(t.ScheduledTasks, tk.Path)
				break
			}
		}
	}
	for _, r := range env.runs {
		if persist.References(r.Value, dirs, names) {
			t.RunEntries = append(t.RunEntries, r)
		}
	}
	sort.Strings(t.Services)
	sort.Strings(t.ScheduledTasks)
}

func addExtra(res *Result, env *Env, p string, installDirs []string) {
	for _, d := range installDirs {
		if wpath.HasPrefix(p, d) || wpath.HasPrefix(d, p) {
			return
		}
	}
	if !winutil.PathExists(p) || block.HasMarker(p) || safety.CheckDeletePath(p, env.Roots) != nil {
		return
	}
	g := GeneralizeProfilePath(p, env.Profiles)
	for _, e := range res.Target.ExtraPaths {
		if strings.EqualFold(e, g) {
			return
		}
	}
	res.Target.ExtraPaths = append(res.Target.ExtraPaths, g)
}

// samePublisher evita confundir apps de otro fabricante con nombre parecido.
func samePublisher(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return true
	}
	fa, fb := strings.Fields(strings.ToLower(a)), strings.Fields(strings.ToLower(b))
	return similar(a, b) || (len(fa) > 0 && len(fb) > 0 && fa[0] == fb[0])
}

func commonSegment(n string) bool {
	switch strings.ToLower(n) {
	case "microsoft", "windows", "programs", "temp", "common files", "packages", "google", "mozilla", "apple", "intel", "nvidia", "amd":
		return true
	}
	return false
}

func inDirs(p string, dirs []string) bool {
	if p == "" {
		return false
	}
	for _, d := range dirs {
		if wpath.HasPrefix(p, d) {
			return true
		}
	}
	return false
}

func nameIn(n string, names []string) bool {
	for _, x := range names {
		if strings.EqualFold(x, n) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Plan de ejecución (lo que se hará ahora mismo con un objetivo)

// Plan son los artefactos concretos y existentes de un objetivo.
type Plan struct {
	Target        config.Target
	Uninstall     []config.UninstallEntry
	InstallDirs   []string // concretas (expandidas)
	Dirs          []string // a borrar (instalación + extra), existentes y seguras
	TombstoneDirs []string
	Shortcuts     []string
	EmptyFolders  []string
	RegistryKeys  []string
	Services      []persist.Service
	Tasks         []persist.Task
	RunEntries    []config.RunEntry
	Appx          []config.AppxRef
	IFEONames     []string
	ExeNames      []string
	FirewallApps  []string // programas con reglas del firewall (solo si se desinstala)
	Rejected      []string // elementos descartados por seguridad
}

// BuildPlan calcula el plan actual de un objetivo. Siempre vuelve a mirar
// el sistema: si la app se reinstaló en otra versión, se detecta aquí.
func BuildPlan(t config.Target, env *Env) *Plan {
	env.load()
	pl := &Plan{Target: t}
	reject := func(err error) {
		if err != nil {
			pl.Rejected = append(pl.Rejected, err.Error())
		}
	}
	var install []string
	for _, d := range t.InstallDirs {
		install = append(install, env.ExpandPath(d)...)
	}
	// Entradas Uninstall actuales.
	keys := map[string]bool{}
	for _, u := range t.Uninstall {
		keys[strings.ToLower(u.Key)] = true
	}
	for _, p := range env.programs {
		byName := MatchesDisplayName(t.MatchDisplayName, p.DisplayName) && samePublisher(t.Publisher, p.Publisher)
		if keys[strings.ToLower(p.Entry.Key)] || byName || programInDirs(p, install) {
			pl.Uninstall = append(pl.Uninstall, p.Entry)
			if loc := wpath.Norm(p.InstallLocation); loc != "" && safety.CheckDeletePath(loc, env.Roots) == nil {
				install = append(install, loc)
			}
		}
	}
	pl.InstallDirs = uniqFold(install)
	// Ejecutables conocidos.
	names := append([]string{}, t.IFEONames...)
	for _, d := range pl.InstallDirs {
		if block.IsTombstone(d) {
			continue
		}
		for _, exe := range exesIn(d) {
			names = append(names, wpath.Base(exe))
		}
	}
	pl.ExeNames = uniqFold(names)
	// Carpetas a borrar.
	var all []string
	all = append(all, pl.InstallDirs...)
	for _, x := range t.ExtraPaths {
		all = append(all, env.ExpandPath(x)...)
	}
	for _, d := range uniqFold(all) {
		if err := safety.CheckDeletePath(d, env.Roots); err != nil {
			reject(err)
			continue
		}
		if block.IsTombstone(d) || !winutil.PathExists(d) {
			continue
		}
		pl.Dirs = append(pl.Dirs, d)
	}
	if t.Tombstone {
		for _, d := range pl.InstallDirs {
			if safety.CheckDeletePath(d, env.Roots) == nil {
				pl.TombstoneDirs = append(pl.TombstoneDirs, d)
			}
		}
	}
	// Servicios.
	for _, s := range env.services {
		want := nameIn(s.Name, t.Services) || inDirs(s.File, pl.InstallDirs) ||
			(nameIn(wpath.Base(s.File), pl.ExeNames) && !wpath.HasPrefix(s.File, env.Roots.SystemRoot))
		if !want {
			continue
		}
		if err := safety.CheckService(s.Name, s.ImagePath, env.Roots); err != nil {
			reject(err)
			continue
		}
		pl.Services = append(pl.Services, s)
	}
	// Tareas.
	for _, tk := range env.tasks {
		want := false
		for _, p := range t.ScheduledTasks {
			if strings.EqualFold(strings.TrimPrefix(p, `\`), strings.TrimPrefix(tk.Path, `\`)) {
				want = true
			}
		}
		for _, c := range tk.Commands {
			if persist.References(c, pl.InstallDirs, pl.ExeNames) {
				want = true
			}
		}
		if !want {
			continue
		}
		if err := safety.CheckTask(tk.Path); err != nil {
			reject(err)
			continue
		}
		pl.Tasks = append(pl.Tasks, tk)
	}
	// Run.
	for _, r := range env.runs {
		want := persist.References(r.Value, pl.InstallDirs, pl.ExeNames)
		for _, x := range t.RunEntries {
			if strings.EqualFold(x.Key, r.Key) && strings.EqualFold(x.Name, r.Name) {
				want = true
			}
		}
		if want {
			pl.RunEntries = append(pl.RunEntries, r)
		}
	}
	// Registro.
	var regs []string
	for _, k := range t.RegistryKeys {
		regs = append(regs, winutil.ExpandUserKey(k)...)
	}
	for _, u := range pl.Uninstall {
		regs = append(regs, u.Key)
		if u.ProductCode != "" {
			regs = append(regs, uninstall.MSIRemnantKeys(u.ProductCode, env.UserSIDs)...)
		}
	}
	for _, n := range pl.ExeNames {
		for _, root := range []string{`HKLM\SOFTWARE\`, `HKLM\SOFTWARE\WOW6432Node\`} {
			k := root + `Microsoft\Windows\CurrentVersion\App Paths\` + n
			if h, err := winutil.OpenRead(k); err == nil {
				v := winutil.ReadString(h, "")
				h.Close()
				if inDirs(strings.Trim(v, `"`), pl.InstallDirs) {
					regs = append(regs, k)
				}
			}
		}
	}
	for _, k := range uniqFold(regs) {
		if err := safety.CheckDeleteKey(k); err != nil {
			reject(err)
			continue
		}
		if winutil.KeyExists(k) {
			pl.RegistryKeys = append(pl.RegistryKeys, k)
		}
	}
	// Accesos directos y carpetas vacías del menú Inicio.
	pl.Shortcuts = uninstall.FindShortcuts(env.Roots, pl.InstallDirs)
	folderNames := []string{CommonName(t.DisplayName)}
	for _, d := range pl.InstallDirs {
		folderNames = append(folderNames, wpath.Base(d))
	}
	pl.EmptyFolders = uninstall.EmptyStartMenuFolders(env.Roots, folderNames)
	pl.Appx = t.Appx
	if t.Action.Removes() {
		pl.FirewallApps = uninstall.FirewallPrograms(pl.InstallDirs)
	}
	if t.BlockIFEO && t.Action != config.ActionUninstall {
		for _, n := range pl.ExeNames {
			if safety.CanBlockExe(n) == nil {
				pl.IFEONames = append(pl.IFEONames, n)
			}
		}
	}
	return pl
}

// Evidence describe qué rastros de la app hay ahora mismo en el equipo.
func (pl *Plan) Evidence(running []*proc.Proc) []string {
	var ev []string
	for _, p := range running {
		ev = append(ev, "proceso "+p.Name+" ("+fmt.Sprint(p.PID)+")")
	}
	if pl.Target.Action == config.ActionKill && !pl.Target.CutPersistence {
		return ev
	}
	for _, s := range pl.Services {
		ev = append(ev, "servicio "+s.Name)
	}
	for _, t := range pl.Tasks {
		if t.Enabled || pl.Target.Action.Removes() {
			ev = append(ev, "tarea "+t.Path)
		}
	}
	for _, r := range pl.RunEntries {
		ev = append(ev, "inicio automático "+r.Name)
	}
	if pl.Target.Action == config.ActionKill {
		return ev
	}
	for _, u := range pl.Uninstall {
		ev = append(ev, "programa instalado "+u.DisplayName)
	}
	for _, d := range pl.Dirs {
		if ents, err := os.ReadDir(d); err == nil && len(ents) > 0 {
			ev = append(ev, "carpeta "+d)
		}
	}
	return ev
}
