package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"appguard/internal/config"
	"appguard/internal/discover"
	"appguard/internal/events"
	"appguard/internal/history"
	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/rules"
	"appguard/internal/safety"
	"appguard/internal/wpath"
)

// demoBackend simula un equipo Windows para probar la interfaz en cualquier
// sistema sin tocar nada. Se usa con "appguard ui --demo".
type demoBackend struct {
	mu      sync.Mutex
	dir     string
	service string
	log     []string
	procs   []demoProc
	roots   safety.Roots
	start   time.Time       // base fija para que los eventos simulados no "rejuvenezcan"
	gone    map[string]bool // programas ya desinstalados (clave o familia en minúsculas)
}

type demoProc struct {
	pid uint32
	v   rules.Static
}

// NewDemo crea el backend de demostración.
func NewDemo() Backend {
	d := &demoBackend{dir: filepath.Join(os.TempDir(), "appguard-demo"), service: "no instalado", start: time.Now()}
	d.roots = safety.DefaultRoots()
	d.roots.Profiles = []string{`C:\Users\demo`}
	add := func(n int, name, path, comp, prod, cmd string) {
		for i := 0; i < n; i++ {
			d.procs = append(d.procs, demoProc{pid: uint32(1000 + len(d.procs)*4), v: rules.Static{Name: name, Path: path, Comp: comp, Prod: prod, Cmd: cmd}})
		}
	}
	add(1, "explorer.exe", `C:\Windows\explorer.exe`, "Microsoft Corporation", "Microsoft® Windows® Operating System", "")
	add(38, "svchost.exe", `C:\Windows\System32\svchost.exe`, "Microsoft Corporation", "Microsoft® Windows® Operating System", "svchost.exe -k netsvcs")
	add(12, "chrome.exe", `C:\Program Files\Google\Chrome\Application\chrome.exe`, "Google LLC", "Google Chrome", "")
	add(1, "fk_8812.exe", `C:\Program Files\FakeIntrusive\bin\fk_8812.exe`, "AppGuard Test", "FakeIntrusive", `"C:\Program Files\FakeIntrusive\bin\fk_8812.exe" watch`)
	add(1, "fk_1290.exe", `C:\Program Files\FakeIntrusive\bin\fk_1290.exe`, "AppGuard Test", "FakeIntrusive", `"C:\Program Files\FakeIntrusive\bin\fk_1290.exe" watch`)
	add(2, "fakehelper.exe", `C:\Users\demo\AppData\Local\FakeIntrusive\fakehelper.exe`, "AppGuard Test", "FakeIntrusive", "")
	add(3, "ShadyUpdate.exe", `C:\Users\demo\AppData\Local\ShadyToolbar\ShadyUpdate.exe`, "Shady Software Ltd", "Shady Toolbar", "")
	add(1, "rundll32.exe", `C:\Windows\System32\rundll32.exe`, "Microsoft Corporation", "Microsoft® Windows® Operating System", `rundll32.exe "C:\ProgramData\ShadyToolbar\st.dll",Run`)
	add(1, "Code.exe", `C:\Users\demo\AppData\Local\Programs\Microsoft VS Code\Code.exe`, "Microsoft Corporation", "Visual Studio Code", "")
	d.seed()
	return d
}

// seed crea una configuración de ejemplo la primera vez que se abre la demo.
func (d *demoBackend) seed() {
	if _, err := os.Stat(d.cfgPath()); err == nil {
		return
	}
	_ = os.MkdirAll(d.dir, 0o755)
	cfg := config.Default()
	cfg.Targets = []config.Target{
		{
			ID: "fakeintrusive", DisplayName: "FakeIntrusive Test App", Publisher: "AppGuard Test", Enabled: true,
			Action: config.ActionKill, CutPersistence: true, BlockIFEO: true,
			ProcessRules:   []config.ProcessRule{{Name: "fk_*.exe"}, {Name: "fakehelper.exe", Path: `*\FakeIntrusive\*`}},
			IFEONames:      []string{"fakehelper.exe"},
			ScheduledTasks: []string{`\FakeIntrusiveUpdate`},
			RunEntries: []config.RunEntry{{Key: `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, Name: "FakeIntrusive",
				Value: `"C:\Users\demo\AppData\Local\FakeIntrusive\fakehelper.exe" --tray`}},
			CreatedAt: d.start.Add(-72 * time.Hour),
		},
		{
			ID: "shady-toolbar", DisplayName: "Shady Toolbar", Publisher: "Shady Software Ltd", Enabled: true,
			Action: config.ActionRemove, CutPersistence: true, BlockIFEO: true, Tombstone: true,
			ProcessRules: []config.ProcessRule{{Company: "Shady Software*"}, {Name: "rundll32.exe", CmdlineContains: `ShadyToolbar\st.dll`}},
			Uninstall:    []config.UninstallEntry{{Key: `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\ShadyToolbar`, DisplayName: "Shady Toolbar Updater"}},
			InstallDirs:  []string{`C:\ProgramData\ShadyToolbar`, `%LOCALAPPDATA%\ShadyToolbar`},
			RegistryKeys: []string{`HKCU\Software\ShadySoftware`},
			Services:     []string{"ShadyUpdateSvc"},
			IFEONames:    []string{"ShadyUpdate.exe"},
			CreatedAt:    d.start.Add(-48 * time.Hour),
		},
	}
	_ = config.Save(d.cfgPath(), cfg)
	st := &config.State{Targets: map[string]*config.TargetState{
		"fakeintrusive": {Kills: 14, Enforcements: 3, LastDetected: d.start.Add(-3 * time.Hour), LastEnforce: d.start.Add(-3 * time.Hour),
			Blocked: 6, LastBlocked: d.start.Add(-time.Hour)},
		"shady-toolbar": {Kills: 5, Enforcements: 2, LastDetected: d.start.Add(-26 * time.Hour), LastEnforce: d.start.Add(-26 * time.Hour),
			PendingReboot: []string{`C:\ProgramData\ShadyToolbar\st.dll`}},
	}}
	_ = config.SaveState(filepath.Join(d.dir, "state.json"), st)
	// Una copia del registro y un informe de ejemplo.
	t0 := d.start.Add(-26 * time.Hour)
	bdir := filepath.Join(d.dir, "backups", t0.Format("20060102-150405")+"_shady-toolbar")
	_ = os.MkdirAll(bdir, 0o755)
	_ = os.WriteFile(filepath.Join(bdir, "HKCU_Software_ShadySoftware.reg"),
		[]byte("Windows Registry Editor Version 5.00\r\n\r\n[HKEY_CURRENT_USER\\Software\\ShadySoftware]\r\n"), 0o644)
	_, _ = history.SaveReport(filepath.Join(d.dir, "reports"), history.Report{Time: t0, TargetID: "shady-toolbar", Name: "Shady Toolbar",
		Action: string(config.ActionRemove), Killed: []string{"ShadyUpdate.exe", "ShadyUpdate.exe", "ShadyUpdate.exe"},
		Removed: []string{`C:\ProgramData\ShadyToolbar`, `C:\Users\demo\AppData\Local\ShadyToolbar`, `HKCU\Software\ShadySoftware`},
		Pending: []string{`C:\ProgramData\ShadyToolbar\st.dll`}, Freed: 187 << 20, BackupDir: bdir}, 0)
}

func (d *demoBackend) IsDemo() bool { return true }

func (d *demoBackend) logf(format string, a ...any) {
	d.mu.Lock()
	d.log = append(d.log, logx.Entry{Time: time.Now(), Level: logx.Info, Msg: fmt.Sprintf(format, a...)}.Format())
	d.mu.Unlock()
}

func prog(name, pub, ver, loc, un, key string, hidden bool) inventory.Program {
	return inventory.Program{
		DisplayName: name, Publisher: pub, Version: ver, InstallLocation: loc, Scope: "Equipo", Hidden: hidden,
		Entry: config.UninstallEntry{Key: `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + key, DisplayName: name, UninstallString: un, InstallLocation: loc},
	}
}

func (d *demoBackend) InstalledPrograms() ([]inventory.Program, error) {
	time.Sleep(300 * time.Millisecond)
	ps := []inventory.Program{
		prog("7-Zip 23.01 (x64)", "Igor Pavlov", "23.01", `C:\Program Files\7-Zip`, `"C:\Program Files\7-Zip\Uninstall.exe"`, "7-Zip", false),
		prog("Google Chrome", "Google LLC", "131.0", `C:\Program Files\Google\Chrome\Application`, `"C:\Program Files\Google\Chrome\Application\131.0\Installer\setup.exe" --uninstall`, "Google Chrome", false),
		prog("CoolPDF Reader 4.2", "CoolPDF Inc.", "4.2.0", `C:\Program Files (x86)\CoolPDF`, `"C:\Program Files (x86)\CoolPDF\unins000.exe"`, "CoolPDF_is1", false),
		prog("FakeIntrusive Test App", "AppGuard Test", "1.0", `C:\Program Files\FakeIntrusive`, `"C:\Program Files\FakeIntrusive\fakeintrusive.exe" uninstall`, "FakeIntrusive", false),
		prog("Shady Toolbar Updater", "Shady Software Ltd", "9.1", "", `MsiExec.exe /X{12345678-ABCD-EF01-2345-6789ABCDEF01}`, "{12345678-ABCD-EF01-2345-6789ABCDEF01}", true),
	}
	ps[4].Entry.WindowsInstaller = true
	ps[4].Entry.ProductCode = "{12345678-ABCD-EF01-2345-6789ABCDEF01}"
	// Tamaños como los de Configuración (EstimatedSize); los que no lo
	// declaran se miden por carpeta con DirSize.
	ps[0].SizeKB, ps[1].SizeKB, ps[4].SizeKB = 5_800, 612_000, 48_000
	d.mu.Lock()
	defer d.mu.Unlock()
	out := ps[:0]
	for _, p := range ps {
		if !d.gone[strings.ToLower(p.Entry.Key)] {
			out = append(out, p)
		}
	}
	return out, nil
}

// DirSize simula la medición de una carpeta (tamaño estable por ruta).
func (d *demoBackend) DirSize(path string) (int64, error) {
	time.Sleep(400 * time.Millisecond)
	if path == "" {
		return 0, fmt.Errorf("sin carpeta de instalación")
	}
	var h uint32 = 2166136261
	for _, c := range strings.ToLower(path) {
		h = (h ^ uint32(c)) * 16777619
	}
	return int64(20+h%1900) << 20, nil
}

// forget quita de los listados lo que se ha desinstalado.
func (d *demoBackend) forget(t config.Target) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gone == nil {
		d.gone = map[string]bool{}
	}
	for _, u := range t.Uninstall {
		d.gone[strings.ToLower(u.Key)] = true
	}
	for _, a := range t.Appx {
		d.gone["appx:"+strings.ToLower(a.Name)] = true
	}
}

func (d *demoBackend) AppxPackages() ([]inventory.Appx, error) {
	time.Sleep(1500 * time.Millisecond)
	all := []inventory.Appx{
		{Name: "king.com.CandyCrushSaga", PackageFamilyName: "king.com.CandyCrushSaga_kgqvnymyfvs32", Version: "1.2", Publisher: "CN=King", Provisioned: true,
			InstallLocation: `C:\Program Files\WindowsApps\king.com.CandyCrushSaga_1.2_x64__kgqvnymyfvs32`},
		{Name: "Microsoft.BingNews", PackageFamilyName: "Microsoft.BingNews_8wekyb3d8bbwe", Version: "4.55",
			InstallLocation: `C:\Program Files\WindowsApps\Microsoft.BingNews_4.55_x64__8wekyb3d8bbwe`},
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []inventory.Appx
	for _, a := range all {
		if !d.gone["appx:"+strings.ToLower(a.Name)] {
			out = append(out, a)
		}
	}
	return out, nil
}

func (d *demoBackend) groups(filter func(rules.Static) bool) []inventory.ProcGroup {
	idx := map[string]int{}
	var out []inventory.ProcGroup
	for _, p := range d.procs {
		if filter != nil && !filter(p.v) {
			continue
		}
		k := strings.ToLower(p.v.Path)
		if i, ok := idx[k]; ok {
			out[i].PIDs = append(out[i].PIDs, p.pid)
			continue
		}
		idx[k] = len(out)
		out = append(out, inventory.ProcGroup{Name: p.v.Name, Path: p.v.Path, Company: p.v.Comp, Product: p.v.Prod, Desc: p.v.Prod, Cmdline: p.v.Cmd, PIDs: []uint32{p.pid}})
	}
	inventory.SortGroups(out)
	return out
}

func (d *demoBackend) ProcessGroups() ([]inventory.ProcGroup, error) {
	time.Sleep(200 * time.Millisecond)
	return d.groups(nil), nil
}

func (d *demoBackend) ValidateRule(r config.ProcessRule) error {
	return safety.ValidateRule(r, d.roots)
}

func (d *demoBackend) PreviewRule(r config.ProcessRule) ([]inventory.ProcGroup, error) {
	if err := d.ValidateRule(r); err != nil {
		return nil, err
	}
	return d.groups(func(s rules.Static) bool { return rules.Match(r, s) }), nil
}

func (d *demoBackend) containers() []string {
	return discover.Containers(`C:\`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData`, d.roots.Profiles)
}

func demoTarget(name, pub string) config.Target {
	return config.Target{ID: config.NewID(name), DisplayName: name, Publisher: pub, Enabled: true,
		Action: config.ActionRemove, BlockIFEO: true, Tombstone: true, CutPersistence: true, CreatedAt: time.Now()}
}

func (d *demoBackend) fill(t *config.Target, dirs []string) {
	for _, dir := range dirs {
		t.InstallDirs = append(t.InstallDirs, discover.GeneralizeProfilePath(dir, d.roots.Profiles))
		t.ProcessRules = append(t.ProcessRules, config.ProcessRule{Path: discover.RulePatternForDir(dir, `C:\Users`, d.roots.Profiles)})
		for _, p := range d.procs {
			if wpath.HasPrefix(p.v.Path, dir) && safety.CanBlockExe(p.v.Name) == nil {
				t.IFEONames = append(t.IFEONames, p.v.Name)
			}
		}
		base := wpath.Base(dir)
		t.ExtraPaths = append(t.ExtraPaths, `%LOCALAPPDATA%\`+base, `C:\ProgramData\`+base)
		t.RegistryKeys = append(t.RegistryKeys, `HKLM\SOFTWARE\`+base, `HKCU\Software\`+base)
		t.Services = append(t.Services, base+"Svc")
		t.ScheduledTasks = append(t.ScheduledTasks, `\`+base+`\Updater`)
		t.RunEntries = append(t.RunEntries, config.RunEntry{Key: `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, Name: base, Value: `"` + dir + `\` + strings.ToLower(base) + `.exe" --tray`})
	}
	c := &config.Config{Targets: []config.Target{*t}}
	c.Normalize()
	*t = c.Targets[0]
}

func (d *demoBackend) FromProgram(p inventory.Program) (Proposal, error) {
	time.Sleep(600 * time.Millisecond)
	t := demoTarget(p.DisplayName, p.Publisher)
	t.Uninstall = []config.UninstallEntry{p.Entry}
	t.MatchDisplayName = discover.CommonName(p.DisplayName) + "*"
	var warns []string
	var dirs []string
	if p.InstallLocation != "" {
		dirs = append(dirs, p.InstallLocation)
	} else {
		warns = append(warns, "No se encontró la carpeta de instalación; se usará el desinstalador y la limpieza del registro.")
	}
	d.fill(&t, dirs)
	return Proposal{Target: t, Warnings: warns}, nil
}

func (d *demoBackend) FromAppx(a inventory.Appx) (Proposal, error) {
	t := demoTarget(a.Name, a.Publisher)
	t.Appx = []config.AppxRef{{Name: a.Name, PackageFamilyName: a.PackageFamilyName}}
	t.ProcessRules = []config.ProcessRule{{Path: `*\WindowsApps\` + a.Name + `_*`}}
	t.BlockIFEO, t.Tombstone = false, false
	var warns []string
	if err := safety.CheckAppx(a.Name); err != nil {
		warns = append(warns, err.Error())
	}
	return Proposal{Target: t, Warnings: warns}, nil
}

func (d *demoBackend) FromProcesses(gs []inventory.ProcGroup) (Proposal, error) {
	time.Sleep(600 * time.Millisecond)
	name := strings.TrimSuffix(gs[0].Name, ".exe")
	if gs[0].Product != "" {
		name = gs[0].Product
	}
	t := demoTarget(name, gs[0].Company)
	var warns []string
	var dirs []string
	for _, g := range gs {
		switch {
		case safety.IsCritical(g.Name):
			warns = append(warns, g.Name+" es un proceso crítico del sistema; se ignora.")
		case safety.IsGeneric(g.Name):
			warns = append(warns, g.Name+" es un ejecutable genérico; usa el modo patrón con su línea de comandos.")
		default:
			if dir := discover.InferInstallDir(g.Path, g.Company, g.Product, d.containers()); dir != "" {
				dirs = append(dirs, dir)
			}
		}
	}
	warns = append(warns, "La app no figura en \"Programas instalados\": se hará limpieza forzada sin desinstalador.")
	seen := map[string]bool{}
	var ud []string
	for _, x := range dirs {
		if !seen[strings.ToLower(x)] {
			seen[strings.ToLower(x)] = true
			ud = append(ud, x)
		}
	}
	if len(ud) == 0 {
		t.Action = config.ActionKill
	}
	d.fill(&t, ud)
	return Proposal{Target: t, Warnings: warns}, nil
}

func (d *demoBackend) FromRule(r config.ProcessRule, name string) (Proposal, error) {
	if err := d.ValidateRule(r); err != nil {
		return Proposal{}, err
	}
	gs, _ := d.PreviewRule(r)
	var p Proposal
	if len(gs) > 0 {
		p, _ = d.FromProcesses(gs)
	} else {
		p = Proposal{Target: demoTarget("App intrusiva", ""), Warnings: []string{"Ahora mismo no hay procesos que coincidan; se vigilará igualmente."}}
		p.Target.Action = config.ActionKill
	}
	if name != "" {
		p.Target.DisplayName = name
	}
	p.Target.ProcessRules = append([]config.ProcessRule{r}, p.Target.ProcessRules...)
	return p, nil
}

func (d *demoBackend) Validate(t *config.Target) ([]error, []string) {
	return safety.ValidateTarget(t, d.roots)
}

func (d *demoBackend) cfgPath() string { return filepath.Join(d.dir, "config.json") }

func (d *demoBackend) LoadConfig() (*config.Config, error) { return config.Load(d.cfgPath()) }
func (d *demoBackend) SaveConfig(c *config.Config) error {
	d.logf("configuración guardada (%d objetivos)", len(c.Targets))
	return config.Save(d.cfgPath(), c)
}
func (d *demoBackend) LoadState() *config.State {
	return config.LoadState(filepath.Join(d.dir, "state.json"))
}

func (d *demoBackend) Apply(t config.Target, dry bool, on func(logx.Entry)) ApplyResult {
	var res ApplyResult
	say := func(lv logx.Level, format string, a ...any) {
		msg := fmt.Sprintf("["+t.DisplayName+"] "+format, a...)
		on(logx.Entry{Time: time.Now(), Level: lv, Msg: msg})
		d.logf("%s", msg)
		time.Sleep(120 * time.Millisecond)
	}
	do := func(desc string) {
		if dry {
			say(logx.Info, "[SIMULACIÓN] %s", desc)
		} else {
			say(logx.Info, "✓ %s", desc)
		}
	}
	if t.Action == config.ActionUninstall {
		t.BlockIFEO, t.Tombstone = false, false
	}
	say(logx.Info, "inicio — acción: %s", t.Action.Label())
	if t.Action.Removes() || t.CutPersistence {
		for _, s := range t.Services {
			do("detener y deshabilitar el servicio " + s)
		}
		for _, s := range t.ScheduledTasks {
			do("deshabilitar la tarea programada " + s)
		}
		for _, r := range t.RunEntries {
			do("quitar el inicio automático \"" + r.Name + "\"")
		}
	}
	for _, p := range d.procs {
		if rules.MatchAny(t.ProcessRules, p.v) {
			do(fmt.Sprintf("finalizar %s (%d)", p.v.Name, p.pid))
			res.Killed = append(res.Killed, p.v.Name)
		}
	}
	if t.Action.Removes() {
		for _, u := range t.Uninstall {
			do("ejecutar el desinstalador oficial de " + u.DisplayName)
		}
		for _, x := range append(append([]string{}, t.InstallDirs...), t.ExtraPaths...) {
			do("borrar " + x)
			res.Removed = append(res.Removed, x)
		}
		for _, k := range t.RegistryKeys {
			do("borrar la clave " + k)
		}
		if t.Tombstone {
			for _, x := range t.InstallDirs {
				do("bloquear la carpeta " + x + " para impedir la reinstalación")
			}
		}
		for _, a := range t.Appx {
			do("desinstalar el paquete de la Store " + a.Name)
		}
	}
	if t.BlockIFEO {
		for _, n := range t.IFEONames {
			do("bloquear la ejecución de " + n + " (IFEO)")
		}
	}
	if dry {
		say(logx.Info, "simulación terminada: no se ha cambiado nada")
	} else {
		say(logx.Info, "terminado: no quedan rastros (%d procesos finalizados)", len(res.Killed))
		if t.Action.Removes() {
			d.forget(t)
			res.Freed = int64(len(res.Removed)) * 93 << 20
		}
		_, _ = history.SaveReport(filepath.Join(d.dir, "reports"), history.Report{Time: time.Now(), TargetID: t.ID, Name: t.DisplayName,
			Action: string(t.Action), Killed: res.Killed, Removed: res.Removed, Freed: res.Freed}, 50)
	}
	return res
}

func (d *demoBackend) Reports(n int) ([]history.Report, error) {
	return history.LoadReports(filepath.Join(d.dir, "reports"), n)
}

func (d *demoBackend) Backups() ([]history.Backup, error) {
	reps, _ := d.Reports(0)
	cfg, _ := d.LoadConfig()
	return history.ListBackups(filepath.Join(d.dir, "backups"), BackupNames(reps, cfg))
}

func (d *demoBackend) RestoreBackup(b history.Backup) []string {
	for _, f := range b.Files {
		d.logf("[DEMO] restaurada la clave %s", history.KeyName(f))
	}
	time.Sleep(300 * time.Millisecond)
	return nil
}

func (d *demoBackend) ExportConfig(path string) error {
	cfg, err := d.LoadConfig()
	if err != nil {
		return err
	}
	return config.Save(path, cfg)
}

func (d *demoBackend) ImportConfig(path string) (int, int, []string, error) {
	src, skipped, err := ReadImport(path, d.Validate)
	if err != nil {
		return 0, 0, nil, err
	}
	cfg, err := d.LoadConfig()
	if err != nil {
		return 0, 0, skipped, err
	}
	added, replaced := cfg.MergeTargets(src)
	return added, replaced, skipped, d.SaveConfig(cfg)
}

func (d *demoBackend) Unblock(t config.Target, on func(logx.Entry)) []string {
	for _, n := range t.IFEONames {
		on(logx.Entry{Level: logx.Info, Msg: "✓ desbloqueado " + n + " (IFEO)"})
	}
	return nil
}

func (d *demoBackend) ServiceStatus() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.service
}

func (d *demoBackend) ServiceAction(a string) (string, error) {
	time.Sleep(700 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	switch a {
	case "install", "start":
		d.service = "en ejecución"
		return "Servicio AppGuard instalado e iniciado (demo).", nil
	case "stop":
		d.service = "detenido"
		return "Servicio detenido (demo).", nil
	case "uninstall", "purge":
		d.service = "no instalado"
		if a == "purge" {
			_ = os.RemoveAll(d.dir)
		}
		return "Servicio eliminado (demo).", nil
	}
	return "", errors.New("acción desconocida")
}

func (d *demoBackend) NotifyService() error { return nil }

func (d *demoBackend) LogTail(n int) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.log) > n {
		return append([]string(nil), d.log[len(d.log)-n:]...), nil
	}
	return append([]string(nil), d.log...), nil
}

func (d *demoBackend) BlockedTail(int) ([]string, error) {
	return []string{time.Now().Add(-time.Hour).Format("2006-01-02 15:04:05") + ` bloqueado C:\Program Files\FakeIntrusive\bin\fk_8812.exe (usuario PC\demo)`}, nil
}

func (d *demoBackend) RecentEvents(n int) ([]events.Event, error) {
	now := d.start
	day := 24 * time.Hour
	var evs []events.Event
	// Actividad de las últimas semanas (para las gráficas de Inicio).
	for _, h := range []struct {
		days  int
		kind  events.Kind
		count int
	}{{29, events.KindKill, 1}, {26, events.KindKill, 2}, {26, events.KindBlocked, 1}, {21, events.KindKill, 1},
		{19, events.KindKill, 3}, {15, events.KindBlocked, 1}, {11, events.KindKill, 2}, {9, events.KindBlocked, 1},
		{7, events.KindKill, 4}, {6, events.KindKill, 1}, {4, events.KindBlocked, 1}, {3, events.KindKill, 2}} {
		e := events.Event{Time: now.Add(-time.Duration(h.days)*day - 5*time.Hour), Kind: h.kind, TargetID: "fakeintrusive",
			Target: "FakeIntrusive Test App", Detail: "fk_8812.exe", Count: h.count}
		evs = append(evs, e)
	}
	evs = append(evs,
		events.Event{Time: now.Add(-26 * time.Hour), Kind: events.KindRemoved, TargetID: "shady-toolbar", Target: "Shady Toolbar Updater", Detail: `programa instalado Shady Toolbar Updater; carpeta C:\ProgramData\ShadyToolbar`, Count: 2},
		events.Event{Time: now.Add(-3 * time.Hour), Kind: events.KindKill, TargetID: "fakeintrusive", Target: "FakeIntrusive Test App", Detail: "fk_8812.exe, fk_1290.exe", Count: 2},
		events.Event{Time: now.Add(-time.Hour), Kind: events.KindBlocked, TargetID: "fakeintrusive", Target: "FakeIntrusive Test App", Detail: "fk_8812.exe", Count: 1},
		events.Event{Time: now.Add(-12 * time.Minute), Kind: events.KindKill, Target: "CoolPDF Reader 4.2", Detail: "coolpdf.exe", Count: 1},
	)
	if len(evs) > n {
		evs = evs[len(evs)-n:]
	}
	return evs, nil
}
