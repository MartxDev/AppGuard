//go:build windows

package space

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows/registry"

	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// Umbrales del análisis completo.
const (
	LargeFile     = 512 << 20
	IdleFolder    = 1 << 30
	IdleAge       = 180 * day
	RegenAge      = 90 * day
	RegenMin      = 50 << 20
	DupMin        = 1 << 20
	dupHashBudget = 20 << 30
	dupTimeBudget = 3 * time.Minute
)

type scanner struct {
	ctx        context.Context
	opts       ScanOptions
	env        Env
	vol        Volume
	now        time.Time
	useAtime   bool
	binCap     int64
	targets    []Volume
	running    map[string]bool
	me         string // perfil del usuario que ejecuta AppGuard
	onProgress func(Progress)

	mu      sync.Mutex
	items   map[string][]Item
	blocked map[string][]string // categoría → apps abiertas
	warns   []string
	prog    Progress

	files, bytes, found atomic.Int64
	path                atomic.Value
}

// Scan analiza un disco.
func Scan(ctx context.Context, opts ScanOptions, onProgress func(Progress)) (*Report, error) {
	vol, err := VolumeInfo(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("no se puede leer %s: %w", opts.Root, err)
	}
	s := &scanner{ctx: ctx, opts: opts, env: NewEnv(), now: time.Now(), onProgress: onProgress,
		items: map[string][]Item{}, blocked: map[string][]string{}, running: runningProcs()}
	s.me = os.Getenv("USERPROFILE")
	vols, _ := Volumes()
	for _, v := range vols {
		if wpath.Equal(v.Root, vol.Root) {
			vol.System = v.System
			continue
		}
		if !v.Removable && v.Free > 10<<30 && (v.FS == "NTFS" || v.FS == "ReFS" || v.FS == "exFAT") {
			s.targets = append(s.targets, v)
		}
	}
	sort.Slice(s.targets, func(i, j int) bool { return s.targets[i].Free > s.targets[j].Free })
	s.vol = vol
	s.binCap = BinCapacity(vol)
	s.useAtime = lastAccessEnabled()
	rep := &Report{Volume: vol, Mode: opts.Mode, Started: s.now, Targets: s.targets, BinCapacity: s.binCap}
	if !winutil.IsElevated() {
		s.warn("Sin permisos de administrador: no se miran las otras cuentas ni las carpetas de Windows.")
	}

	names := []string{"Papelera y temporales", "Navegadores y aplicaciones", "Windows", "Docker"}
	if opts.Mode == Full {
		names = append(names, "Recorrer el disco", "Duplicados")
	}
	for _, n := range names {
		s.prog.Phases = append(s.prog.Phases, Phase{Name: n})
	}
	stop := make(chan struct{})
	var tick sync.WaitGroup
	if onProgress != nil {
		tick.Add(1)
		go func() {
			defer tick.Done()
			t := time.NewTicker(200 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					onProgress(s.snapshot())
				}
			}
		}()
	}
	defer func() {
		close(stop)
		tick.Wait()
	}()

	s.phase(0)
	s.scanRecycle()
	s.scanLocations(CatTemp, CatThumbs)
	s.scanInstallers()
	s.phase(1)
	s.scanLocations(CatBrowsers, CatApps, CatDevCache, CatDevStore)
	s.phase(2)
	s.scanLocations(CatDumps, CatWinUpdate)
	s.scanWindows()
	s.phase(3)
	rep.DockerSparse = s.scanDocker()
	if opts.Mode == Full && ctx.Err() == nil {
		s.phase(4)
		w := s.walk()
		s.phase(5)
		s.duplicates(w.dups)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.phase(len(s.prog.Phases))

	for id, its := range s.items {
		sort.SliceStable(its, func(i, j int) bool { return its[i].Bytes > its[j].Bytes })
		c := NewCategory(id, its)
		if b := s.blocked[id]; len(b) > 0 {
			msg := strings.Join(b, ", ") + " está abierto: su caché no se incluye. Ciérralo y vuelve a analizar."
			if len(b) > 1 {
				msg = strings.Join(b, ", ") + " están abiertos: su caché no se incluye. Ciérralos y vuelve a analizar."
			}
			c.Note = msg
		}
		if id == CatDockerCmp && len(its) > 0 && its[0].Bytes == 0 {
			c.Precision = Unknown
		}
		rep.Categories = append(rep.Categories, c)
	}
	for id, b := range s.blocked {
		if _, ok := s.items[id]; !ok {
			c := NewCategory(id, nil)
			c.Blocked = strings.Join(b, ", ") + " abierto"
			rep.Categories = append(rep.Categories, c)
		}
	}
	SortCategories(rep.Categories)
	rep.Warnings = s.warns
	rep.Files = s.files.Load()
	rep.Scanned = s.bytes.Load()
	rep.Ended = time.Now()
	return rep, nil
}

func (s *scanner) warn(w string) {
	s.mu.Lock()
	s.warns = append(s.warns, w)
	s.mu.Unlock()
}

func (s *scanner) phase(i int) {
	s.mu.Lock()
	for j := range s.prog.Phases {
		s.prog.Phases[j].Done = j < i
	}
	s.prog.Current = i
	s.mu.Unlock()
}

func (s *scanner) snapshot() Progress {
	s.mu.Lock()
	p := s.prog
	p.Phases = append([]Phase(nil), s.prog.Phases...)
	s.mu.Unlock()
	p.Files = s.files.Load()
	p.Bytes = s.bytes.Load()
	p.Found = s.found.Load()
	if v, ok := s.path.Load().(string); ok {
		p.Path = v
	}
	return p
}

// add guarda un elemento después de comprobar que su limpieza pasaría las
// mismas reglas que se aplican al limpiar: lo que no las pasa no se enseña.
func (s *scanner) add(cat string, it Item) {
	if it.Bytes <= 0 && cat != CatComponents && cat != CatDockerCmp {
		return
	}
	if !(len(it.Actions) == 1 && it.Actions[0] == ActUninstall) {
		if err := CheckOp(it.Op, s.env, s.vol); err != nil {
			return
		}
	}
	if it.ID == "" {
		it.ID = cat + ":" + strings.ToLower(it.Op.Path) + "|" + it.Op.Pattern + "|" + it.Op.Command + "|" + it.Op.Arg
	}
	s.mu.Lock()
	s.items[cat] = append(s.items[cat], it)
	if i := s.prog.Current; i < len(s.prog.Phases) {
		s.prog.Phases[i].Found += it.Bytes
	}
	s.mu.Unlock()
	s.found.Add(it.Bytes)
}

// owner es el nombre del perfil al que pertenece p, si no es el del usuario
// que ejecuta AppGuard.
func (s *scanner) owner(p string) string {
	for _, pr := range s.env.Profiles {
		if wpath.HasPrefix(p, pr.Dir) {
			if s.me != "" && wpath.Equal(pr.Dir, s.me) {
				return ""
			}
			return pr.Name
		}
	}
	return ""
}

func (s *scanner) tooBig(n int64) bool { return s.binCap <= 0 || n > s.binCap/10*9 }

// ---------------------------------------------------------------------------
// Ubicaciones conocidas

// expandGlob resuelve el «*» de una ruta (un perfil de navegador…).
func expandGlob(pattern, marker string) []string {
	i := strings.Index(pattern, `\*`)
	if i < 0 {
		if fi, err := os.Lstat(pattern); err == nil && fi.IsDir() && !isReparse(pattern) {
			return []string{pattern}
		}
		return nil
	}
	prefix, suffix := pattern[:i], strings.TrimPrefix(pattern[i+2:], `\`)
	ents, err := os.ReadDir(prefix)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		base := join(prefix, e.Name())
		if marker != "" {
			if _, err := os.Lstat(join(base, marker)); err != nil {
				continue
			}
		}
		p := base
		if suffix != "" {
			p = join(base, suffix)
		}
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() && !isReparse(p) && !isReparse(base) {
			out = append(out, p)
		}
	}
	return out
}

func (s *scanner) scanLocations(cats ...string) {
	want := map[string]bool{}
	for _, c := range cats {
		want[c] = true
	}
	for _, l := range Locations() {
		if !want[l.Cat] || s.ctx.Err() != nil {
			continue
		}
		open := ""
		for _, p := range l.Procs {
			if s.running[p] {
				open = l.App
			}
		}
		for _, pat := range l.Expand(s.env) {
			if !wpath.HasPrefix(pat, s.vol.Root) {
				continue
			}
			for _, dir := range expandGlob(pat, l.Marker) {
				s.path.Store(dir)
				var res sweepResult
				rule := sweepRule{MinAge: l.MinAge, Pattern: l.Pattern, Recursive: l.Kind == OpContents || l.Recursive, Seen: &s.files}
				sweep(s.ctx, dir, rule, s.vol.Cluster, s.now, nil, &res)
				if res.Bytes == 0 {
					continue
				}
				if open != "" {
					s.mu.Lock()
					if !containsStr(s.blocked[l.Cat], open) {
						s.blocked[l.Cat] = append(s.blocked[l.Cat], open)
					}
					s.mu.Unlock()
					continue
				}
				label := l.Label
				if strings.Contains(l.Rel, "*") {
					label += " (" + wpath.Base(wpath.Dir(dir)) + ")"
				}
				if l.App != "" {
					label += " · " + wpath.Base(dir)
				}
				s.add(l.Cat, Item{Label: label, Path: dir, Bytes: res.Bytes, Files: res.Files, LastUsed: res.Latest,
					Owner: s.owner(dir), Op: Op{Kind: l.Kind, Path: dir, Pattern: l.Pattern, MinAge: l.MinAge}})
			}
		}
	}
}

func containsStr(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Papelera

// binDirs son las papeleras de cada cuenta en un disco.
func binDirs(root string) []string {
	base := join(root, "$Recycle.Bin")
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(strings.ToUpper(e.Name()), "S-1-") && e.Type()&os.ModeSymlink == 0 {
			out = append(out, join(base, e.Name()))
		}
	}
	return out
}

var binSkip = map[string]bool{"desktop.ini": true}

func (s *scanner) scanRecycle() {
	var total sweepResult
	var who []string
	for _, d := range binDirs(s.vol.Root) {
		var r sweepResult
		sweep(s.ctx, d, sweepRule{Recursive: true, Skip: binSkip, Seen: &s.files}, s.vol.Cluster, s.now, nil, &r)
		if r.Bytes == 0 {
			continue
		}
		total.Bytes += r.Bytes
		total.Files += r.Files
		name := winutil.UserName(wpath.Base(d))
		if name == "" {
			name = wpath.Base(d)
		}
		who = append(who, name+" "+fmtBytes(r.Bytes))
	}
	if total.Bytes == 0 {
		return
	}
	s.add(CatRecycle, Item{ID: CatRecycle, Label: "Papelera de " + s.vol.Letter(), Detail: strings.Join(who, " · "),
		Bytes: total.Bytes, Files: total.Files, Op: Op{Kind: OpRecycleBin, Path: s.vol.Root}})
}

// ---------------------------------------------------------------------------
// Instaladores en Descargas

func (s *scanner) scanInstallers() {
	for _, pr := range s.env.Profiles {
		dir := wpath.Join(pr.Dir, "Downloads")
		if !wpath.HasPrefix(dir, s.vol.Root) || isReparse(dir) {
			continue
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			p := join(dir, e.Name())
			k := kindOf(p)
			if k != kindInstaller && k != kindDiskImage {
				continue
			}
			fi, err := e.Info()
			if err != nil || fi.Size() < 1<<20 {
				continue
			}
			attrs, ct, at, mt := attrsOf(fi)
			if attrs&0x400 != 0 || cloudOnly(attrs) {
				continue
			}
			lu := s.lastUse(ct, at, mt)
			if s.now.Sub(lu) < 30*day {
				continue
			}
			b := allocated(p, fi.Size(), attrs, s.vol.Cluster)
			s.add(CatInstallers, Item{Label: e.Name(), Path: p, Detail: dir, Bytes: b, Files: 1, LastUsed: lu, Owner: s.owner(p),
				Personal: true, TooBigForBin: s.tooBig(b), Op: Op{Kind: OpFile, Path: p, Size: fi.Size(), ModTime: mt}})
		}
	}
}

func (s *scanner) lastUse(ct, at, mt time.Time) time.Time {
	if !s.useAtime {
		at = time.Time{}
	}
	return lastUse(ct, at, mt)
}

// lastAccessEnabled indica si NTFS registra la fecha de último acceso.
func lastAccessEnabled() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\FileSystem`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("NtfsDisableLastAccessUpdate")
	return err == nil && v&1 == 0
}

// ---------------------------------------------------------------------------
// Windows

func (s *scanner) scanWindows() {
	r := s.env.Roots
	if !s.vol.System {
		return
	}
	// Optimización de distribución: su caché la mide Windows en esta carpeta.
	do := wpath.Join(r.SystemRoot, `ServiceProfiles\NetworkService\AppData\Local\Microsoft\Windows\DeliveryOptimization\Cache`)
	if res := treeInfo(s.ctx, do, s.vol.Cluster); res.Bytes > 0 {
		s.add(CatDeliveryOpt, Item{Label: "Caché de Optimización de distribución", Path: do, Bytes: res.Bytes, Files: res.Files,
			Op: Op{Kind: OpCommand, Command: CmdDeliveryOpt}})
	}
	if winutil.IsElevated() {
		s.add(CatComponents, Item{Label: "Almacén de componentes (WinSxS)", Detail: "DISM /StartComponentCleanup",
			Op: Op{Kind: OpCommand, Command: CmdComponentCleanup}})
	}
	// Windows.old
	old := wpath.Join(r.SystemDrive, "Windows.old")
	if fi, err := os.Lstat(old); err == nil && fi.IsDir() && !isReparse(old) {
		s.path.Store(old)
		res := treeInfo(s.ctx, old, s.vol.Cluster)
		s.add(CatWindowsOld, Item{Label: "Windows.old", Path: old, Bytes: res.Bytes, Files: res.Files, LastUsed: res.Latest,
			Op: Op{Kind: OpDir, Path: old}})
	}
	// Hibernación
	if ents, err := os.ReadDir(s.vol.Root); err == nil {
		for _, e := range ents {
			if strings.EqualFold(e.Name(), "hiberfil.sys") {
				if fi, err := e.Info(); err == nil && fi.Size() > 0 {
					s.add(CatHibernate, Item{Label: "hiberfil.sys", Path: join(s.vol.Root, e.Name()),
						Bytes: roundCluster(fi.Size(), s.vol.Cluster), Op: Op{Kind: OpCommand, Command: CmdHibernateOff}})
				}
			}
		}
	}
	s.scanRestorePoints()
}

// restoreInfo es lo que ocupan los puntos de restauración del disco.
type restoreInfo struct {
	Used   int64
	Points []struct {
		Seq  uint32 `json:"SequenceNumber"`
		Desc string `json:"Description"`
	}
}

func readRestorePoints(letter string) (restoreInfo, error) {
	script := fmt.Sprintf(`$g=(Get-CimInstance Win32_Volume|?{$_.DriveLetter -eq '%s'}).DeviceID
$u=0; Get-CimInstance Win32_ShadowStorage|?{$_.Volume.DeviceID -eq $g}|%%{$u+=[int64]$_.UsedSpace}
$p=@(Get-CimInstance -Namespace root/default -ClassName SystemRestore -ErrorAction SilentlyContinue|Sort-Object SequenceNumber|Select-Object SequenceNumber,Description)
ConvertTo-Json -Compress -Depth 3 @{Used=$u;Points=$p}`, letter)
	out, err := winutil.PowerShell(time.Minute, script)
	var ri restoreInfo
	if err != nil {
		return ri, err
	}
	out = strings.TrimSpace(out)
	if i := strings.IndexByte(out, '{'); i >= 0 {
		out = out[i:]
	}
	err = json.Unmarshal([]byte(out), &ri)
	return ri, err
}

func (s *scanner) scanRestorePoints() {
	if !winutil.IsElevated() {
		return
	}
	ri, err := readRestorePoints(s.vol.Letter())
	if err != nil || len(ri.Points) < 2 || ri.Used <= 0 {
		return
	}
	n := len(ri.Points)
	b := ri.Used / int64(n) * int64(n-1)
	s.add(CatRestore, Item{Label: fmt.Sprintf("%d puntos de restauración (se conserva el último)", n-1), Detail: ri.Points[n-1].Desc,
		Bytes: b, Op: Op{Kind: OpCommand, Command: CmdRestorePoints}})
}

// ---------------------------------------------------------------------------
// Docker

func (s *scanner) scanDocker() (sparse bool) {
	st := probeDocker(s.ctx, s.env, s.vol)
	if st == nil {
		return false
	}
	if st.Warn != "" {
		s.warn(st.Warn)
	}
	if st.Running {
		if b := st.DF.BuildCache.Reclaimable; b > 0 {
			s.add(CatDockerBuild, Item{ID: CatDockerBuild, Label: "Caché de docker build", Detail: fmt.Sprintf("%d entradas", st.DF.BuildCache.Total),
				Bytes: b, Op: Op{Kind: OpCommand, Command: CmdDockerBuildCache}})
		}
		var dang, unused int64
		var nd int
		var names []string
		for _, im := range st.Detail.Images {
			if im.Containers > 0 {
				continue
			}
			if im.Dangling() {
				dang += im.Unique
				nd++
			} else {
				unused += im.Unique
				names = append(names, im.Repository+":"+im.Tag)
			}
		}
		if dang > 0 {
			s.add(CatDockerDang, Item{ID: CatDockerDang, Label: fmt.Sprintf("%d imágenes <none>", nd), Bytes: dang,
				Op: Op{Kind: OpCommand, Command: CmdDockerDangling}})
		}
		if unused > 0 {
			det := strings.Join(names, ", ")
			if len(names) > 5 {
				det = strings.Join(names[:5], ", ") + fmt.Sprintf(" y %d más", len(names)-5)
			}
			s.add(CatDockerImages, Item{ID: CatDockerImages, Label: fmt.Sprintf("%d imágenes sin usar", len(names)), Detail: det,
				Bytes: unused, Op: Op{Kind: OpCommand, Command: CmdDockerUnusedImages}})
		}
		if c := st.DF.Containers; c.Reclaimable > 0 {
			s.add(CatDockerCont, Item{ID: CatDockerCont, Label: fmt.Sprintf("%d contenedores parados", c.Total-c.Active), Bytes: c.Reclaimable,
				Op: Op{Kind: OpCommand, Command: CmdDockerContainers}})
		}
		for _, v := range st.Detail.Volumes {
			if v.Links > 0 || v.Size <= 0 {
				continue
			}
			label := v.Name
			if v.Anonymous && len(label) > 12 {
				label = "Volumen anónimo " + label[:12]
			}
			s.add(CatDockerVols, Item{ID: CatDockerVols + ":" + v.Name, Label: label, Bytes: v.Size, Actions: []Action{ActDelete},
				Suggest: ActKeep, Reason: "Puede tener datos que no están en otro sitio",
				Op: Op{Kind: OpCommand, Command: CmdDockerVolume, Arg: v.Name}})
		}
	}
	if st.Sparse {
		return true
	}
	it := Item{ID: CatDockerCmp, Label: "Disco virtual de Docker", Path: st.Disk, Detail: "Ocupa " + fmtBytes(st.Alloc) + " en Windows",
		Op: Op{Kind: OpCommand, Command: CmdDockerCompact, Arg: st.Disk}}
	if st.Running {
		slack := st.Alloc - st.DF.Total() - dockerSlack
		if slack < 512<<20 && !s.anyDockerSelectable() {
			return false
		}
		if slack > 0 {
			it.Bytes = slack
		}
	}
	s.add(CatDockerCmp, it)
	return false
}

func (s *scanner) anyDockerSelectable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range []string{CatDockerBuild, CatDockerDang, CatDockerImages, CatDockerCont, CatDockerVols} {
		if len(s.items[c]) > 0 {
			return true
		}
	}
	return false
}
