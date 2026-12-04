//go:build windows

package space

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"appguard/internal/wpath"
)

const (
	fProgram uint8 = 1 << iota // dentro de Program Files
	fRegen                     // carpeta que se regenera (node_modules…)
	fInRegen                   // dentro de una de ellas
	// fTool: carpeta de una herramienta (.android, .gradle, .vscode…) o
	// dentro de una: sus archivos son de la herramienta, no del usuario.
	fTool
	// fProject: proyecto de código (o dentro de uno): sus archivos se
	// parecen entre sí por construcción y no se tratan como duplicados.
	fProject
	// fLibs: la carpeta tiene bibliotecas (.dll): con un .exe, es un programa.
	fLibs
)

// dnode es una carpeta del recorrido.
type dnode struct {
	path   string
	name   string
	parent *dnode
	kids   []*dnode
	depth  int
	flags  uint8
	regen  string
	exes   []string
	// Lo de sus propios archivos…
	size, media, zip int64
	files            int
	maxT             time.Time
	hist             [12]uint32
	// …y lo de todo su árbol (tras aggregate).
	aSize, aMedia, aZip int64
	aFiles              int
	aMaxT               time.Time
	aHist               [12]uint32
}

// fileRec es un archivo que interesa (grande o candidato a duplicado).
type fileRec struct {
	path         string
	size, alloc  int64
	ctime, mtime time.Time
	lu           time.Time
	node         *dnode
}

type walkResult struct {
	root  *dnode
	large []fileRec
	dups  []fileRec
}

// excluded son las carpetas que no se recorren: Windows, datos de programas
// y de cada perfil (AppData), y las carpetas del sistema en la raíz.
func (s *scanner) excluded() map[string]bool {
	ex := map[string]bool{}
	add := func(p string) {
		if p != "" {
			ex[wpath.Lower(p)] = true
		}
	}
	r := s.env.Roots
	add(r.SystemRoot)
	add(r.ProgramData)
	for _, p := range s.env.Profiles {
		add(wpath.Join(p.Dir, "AppData"))
	}
	for _, n := range []string{"$Recycle.Bin", "System Volume Information", "Recovery", "$WinREAgent", "Windows.old",
		"$Windows.~BT", "$Windows.~WS", "Config.Msi", "$SysReset", "$GetCurrent", "$AV_ASW", "OneDriveTemp", "Windows"} {
		add(join(s.vol.Root, n))
	}
	return ex
}

// walk recorre el disco en paralelo, sin seguir enlaces ni uniones.
func (s *scanner) walk() walkResult {
	ex := s.excluded()
	progs := []string{}
	for _, d := range []string{s.env.Roots.ProgramFiles, s.env.Roots.ProgramFilesX86} {
		if d != "" {
			progs = append(progs, d)
		}
	}
	root := &dnode{path: strings.TrimSuffix(s.vol.Root, `\`), name: s.vol.Letter()}
	var res walkResult
	res.root = root
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, runtime.NumCPU()))
	var visit func(n *dnode)
	visit = func(n *dnode) {
		if s.ctx.Err() != nil {
			return
		}
		s.path.Store(n.path)
		dir := n.path
		if len(dir) == 2 {
			dir += `\`
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		names := make(map[string]bool, len(ents))
		for _, e := range ents {
			names[strings.ToLower(e.Name())] = true
		}
		if isProject(names) {
			n.flags |= fProject
		}
		if n.flags&fInRegen == 0 && (n.name == ".venv" || n.name == "venv") && names["pyvenv.cfg"] &&
			n.parent != nil && n.parent.flags&fTool == 0 {
			n.flags |= fRegen
			n.regen = RegenDirs[n.name]
		}
		var large, dups []fileRec
		for _, e := range ents {
			name := e.Name()
			p := n.path + `\` + name
			fi, err := e.Info()
			if err != nil {
				continue
			}
			attrs, ct, at, mt := attrsOf(fi)
			if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
				continue
			}
			if fi.IsDir() {
				if ex[strings.ToLower(p)] {
					continue
				}
				k := &dnode{path: p, name: strings.ToLower(name), parent: n, depth: n.depth + 1, flags: n.flags &^ fRegen}
				if n.flags&(fRegen|fInRegen) != 0 {
					k.flags |= fInRegen
				}
				if strings.HasPrefix(name, ".") || (attrs&windows.FILE_ATTRIBUTE_HIDDEN != 0 && n.depth > 0) {
					k.flags |= fTool
				}
				if n.depth == 0 {
					for _, pf := range progs {
						if wpath.Equal(p, pf) {
							k.flags |= fProgram
						}
					}
				}
				if k.flags&fInRegen == 0 && n.flags&fTool == 0 && isRegen(k.name, names) {
					k.flags |= fRegen
					k.regen = RegenDirs[k.name]
				}
				n.kids = append(n.kids, k)
				continue
			}
			s.files.Add(1)
			s.bytes.Add(fi.Size())
			if attrs&windows.FILE_ATTRIBUTE_SYSTEM != 0 && n.depth == 0 {
				continue // pagefile.sys, hiberfil.sys…
			}
			alloc := allocated(p, fi.Size(), attrs, s.vol.Cluster)
			lu := s.lastUse(ct, at, mt)
			n.size += alloc
			n.files++
			if lu.After(n.maxT) {
				n.maxT = lu
			}
			if m := MonthsAgo(lu, s.now); m >= 0 {
				n.hist[m]++
			}
			switch kindOf(p) {
			case kindVideo, kindPhoto, kindAudio:
				n.media += alloc
			}
			if zipKind(p) {
				n.zip += alloc
			}
			switch wpath.Ext(name) {
			case ".exe":
				n.exes = append(n.exes, strings.ToLower(name))
			case ".dll":
				n.flags |= fLibs
			}
			if cloudOnly(attrs) || n.flags&(fProgram|fInRegen|fRegen|fTool) != 0 || n.depth == 0 ||
				attrs&(windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_HIDDEN) != 0 {
				continue
			}
			rec := fileRec{path: p, size: fi.Size(), alloc: alloc, ctime: ct, mtime: mt, lu: lu, node: n}
			if fi.Size() >= LargeFile {
				large = append(large, rec)
			}
			if fi.Size() >= DupMin && alloc > 0 && n.flags&fProject == 0 && dupKind(p) {
				dups = append(dups, rec)
			}
		}
		if len(large) > 0 || len(dups) > 0 {
			mu.Lock()
			res.large = append(res.large, large...)
			res.dups = append(res.dups, dups...)
			mu.Unlock()
		}
		for _, k := range n.kids {
			select {
			case sem <- struct{}{}:
				wg.Add(1)
				go func(k *dnode) {
					defer wg.Done()
					defer func() { <-sem }()
					visit(k)
				}(k)
			default:
				visit(k)
			}
		}
	}
	visit(root)
	wg.Wait()
	if s.ctx.Err() != nil {
		return res
	}
	aggregate(root)
	s.largeFiles(res.large)
	s.regenDirs(root)
	s.idleFolders(root)
	return res
}

// isRegen indica si una carpeta se regenera, por lo que hay a su lado.
func isRegen(name string, siblings map[string]bool) bool {
	switch name {
	case "node_modules":
		return siblings["package.json"]
	case "target":
		return siblings["cargo.toml"]
	case "obj":
		for n := range siblings {
			if strings.HasSuffix(n, ".csproj") || strings.HasSuffix(n, ".fsproj") || strings.HasSuffix(n, ".vbproj") {
				return true
			}
		}
	case "library":
		return siblings["assets"] && siblings["projectsettings"]
	case ".gradle":
		return siblings["build.gradle"] || siblings["build.gradle.kts"] || siblings["settings.gradle"] || siblings["settings.gradle.kts"]
	}
	return false
}

// projectMarkers son archivos o carpetas que indican un proyecto de código.
var projectMarkers = []string{".git", "package.json", "pubspec.yaml", "go.mod", "cargo.toml", "build.gradle", "build.gradle.kts",
	"settings.gradle", "pom.xml", "cmakelists.txt", "makefile", "composer.json", "gemfile", "pyproject.toml", "setup.py",
	"requirements.txt", "projectsettings", ".svn", ".hg"}

func isProject(names map[string]bool) bool {
	for _, m := range projectMarkers {
		if names[m] {
			return true
		}
	}
	for n := range names {
		if strings.HasSuffix(n, ".sln") || strings.HasSuffix(n, ".csproj") || strings.HasSuffix(n, ".vcxproj") ||
			strings.HasSuffix(n, ".xcodeproj") || strings.HasSuffix(n, ".uproject") {
			return true
		}
	}
	return false
}

// dupKind son los archivos que se buscan duplicados: documentos, fotos,
// música, vídeo, comprimidos e instaladores (lo que el usuario guarda dos
// veces por descuido). Nunca binarios ni datos de programas, que pueden
// coincidir a propósito.
func dupKind(p string) bool {
	switch kindOf(p) {
	case kindVideo, kindPhoto, kindAudio, kindArchive, kindInstaller:
		return true
	}
	switch wpath.Ext(p) {
	case ".iso", ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp", ".rtf", ".epub",
		".jpg", ".jpeg", ".png", ".gif", ".heic", ".webp", ".bmp", ".mp3", ".m4a", ".aac", ".ogg", ".opus", ".wma":
		return true
	}
	return false
}

// dupCandidate descarta, ya con el árbol completo, las copias que forman
// parte de un programa: dentro de una carpeta (o subcarpeta de una) con
// ejecutables y bibliotecas, cada copia la usa su programa aunque sea
// idéntica a otra. Los .exe solo cuentan como duplicados en Descargas
// (instaladores bajados dos veces).
func dupCandidate(r fileRec) bool {
	if wpath.Ext(r.path) == ".exe" && !inDownloads(r.node) {
		return false
	}
	for n := r.node; n != nil && n.depth > 0; n = n.parent {
		if len(n.exes) > 0 && n.flags&fLibs != 0 {
			return false
		}
	}
	return true
}

func inDownloads(n *dnode) bool {
	for ; n != nil && n.depth > 0; n = n.parent {
		if n.name == "downloads" || n.name == "descargas" {
			return true
		}
	}
	return false
}

// zipKind son los archivos que NTFS comprime bien.
func zipKind(p string) bool {
	switch kindOf(p) {
	case kindText, kindPhoto, kindAudio:
		switch wpath.Ext(p) {
		case ".cr2", ".cr3", ".nef", ".arw", ".dng", ".raf", ".orf", ".rw2", ".flac":
			return false // ya van comprimidos
		}
		return true
	}
	return false
}

func aggregate(n *dnode) {
	n.aSize, n.aFiles, n.aMaxT, n.aMedia, n.aZip, n.aHist = n.size, n.files, n.maxT, n.media, n.zip, n.hist
	for _, k := range n.kids {
		aggregate(k)
		n.aSize += k.aSize
		n.aFiles += k.aFiles
		n.aMedia += k.aMedia
		n.aZip += k.aZip
		if k.aMaxT.After(n.aMaxT) {
			n.aMaxT = k.aMaxT
		}
		for i := range n.aHist {
			n.aHist[i] += k.aHist[i]
		}
	}
}

func hist16(h [12]uint32) (out [12]uint16) {
	for i, v := range h {
		if v > 65535 {
			v = 65535
		}
		out[i] = uint16(v)
	}
	return out
}

func (s *scanner) canMove(n int64) bool {
	return len(s.targets) > 0 && s.targets[0].Free > n+5<<30
}

func (s *scanner) canCompress() bool {
	return strings.EqualFold(s.vol.FS, "NTFS") && s.vol.Cluster <= 4096
}

// ---------------------------------------------------------------------------
// Archivos grandes

func (s *scanner) largeFiles(recs []fileRec) {
	for _, f := range recs {
		if links, _, err := fileIdentity(f.path); err != nil || links > 1 {
			continue // con enlaces duros no se libera nada al borrarlo
		}
		ratio := 0.0
		if s.canCompress() && Compressible(f.path) {
			ratio = sampleRatio(f.path)
		}
		facts := FileFacts{Path: f.path, Size: f.alloc, LastUsed: f.lu, CanMove: s.canMove(f.alloc), CanCompress: s.canCompress(), Ratio: ratio}
		if kindOf(f.path) == kindArchive {
			ext := wpath.Ext(f.path)
			sib := strings.TrimSuffix(f.path, f.path[len(f.path)-len(ext):])
			if fi, err := os.Lstat(sib); err == nil && fi.IsDir() {
				facts.Extracted = sib
			}
		}
		act, why, acts := SuggestFile(facts, s.now)
		it := Item{ID: CatLarge + ":" + strings.ToLower(f.path), Label: wpath.Base(f.path), Path: f.path, Detail: wpath.Dir(f.path),
			Bytes: f.alloc, Files: 1, LastUsed: f.lu, Owner: s.owner(f.path), Suggest: act, Reason: why, Actions: acts, Ratio: ratio,
			Personal: true, TooBigForBin: s.tooBig(f.alloc), Op: Op{Kind: OpFile, Path: f.path, Size: f.size, ModTime: f.mtime}}
		if m := MonthsAgo(f.lu, s.now); m >= 0 {
			it.Activity[m] = 1
		}
		s.add(CatLarge, it)
	}
}

// sampleRatio estima cuánto se ahorraría comprimiendo, con una muestra del
// principio del archivo (NTFS comprime algo peor que deflate).
func sampleRatio(path string) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	buf := make([]byte, 4<<20)
	n, _ := io.ReadFull(f, buf)
	if n < 64<<10 {
		return 0
	}
	var out bytes.Buffer
	w, _ := flate.NewWriter(&out, flate.BestSpeed)
	_, _ = w.Write(buf[:n])
	_ = w.Close()
	r := (1 - float64(out.Len())/float64(n)) * 0.75
	if r < 0 {
		r = 0
	}
	return r
}

// ---------------------------------------------------------------------------
// Carpetas que se regeneran

func (s *scanner) regenDirs(n *dnode) {
	if n.flags&fRegen != 0 {
		if n.aSize >= RegenMin && n.parent != nil {
			// Actividad del proyecto sin contar la propia carpeta regenerable.
			proj := n.parent.maxT
			for _, k := range n.parent.kids {
				if k.flags&fRegen == 0 && k.aMaxT.After(proj) {
					proj = k.aMaxT
				}
			}
			if s.now.Sub(proj) >= RegenAge {
				s.add(CatRegen, Item{Label: wpath.Base(n.parent.path) + `\` + wpath.Base(n.path), Path: n.path, Detail: n.regen,
					Bytes: n.aSize, Files: n.aFiles, LastUsed: proj, Owner: s.owner(n.path), Activity: hist16(n.aHist),
					Op: Op{Kind: OpDir, Path: n.path, Regen: true, ModTime: n.aMaxT}})
			}
		}
		return
	}
	for _, k := range n.kids {
		s.regenDirs(k)
	}
}

// ---------------------------------------------------------------------------
// Carpetas sin uso

// container indica una carpeta que se recorre por dentro pero que nunca se
// propone entera: la raíz, Users, cada perfil y sus carpetas (Documentos,
// Descargas…), y Program Files.
func (s *scanner) container(n *dnode) bool {
	if n.depth == 0 || n.flags&fProgram != 0 && n.depth == 1 {
		return true
	}
	for _, p := range s.env.Profiles {
		if wpath.Equal(n.path, wpath.Dir(p.Dir)) || wpath.Equal(n.path, p.Dir) || wpath.Equal(wpath.Dir(n.path), p.Dir) {
			return true
		}
	}
	users := wpath.Join(s.vol.Root, "Users")
	return wpath.Equal(n.path, users) || wpath.Equal(wpath.Dir(n.path), users) || wpath.Equal(wpath.Dir(wpath.Dir(n.path)), users)
}

// prefetch devuelve cuándo se ejecutó por última vez cada programa según
// Windows (carpeta Prefetch). nil si no se puede leer.
func (s *scanner) prefetch() map[string]time.Time {
	ents, err := os.ReadDir(wpath.Join(s.env.Roots.SystemRoot, "Prefetch"))
	if err != nil || len(ents) == 0 {
		return nil
	}
	out := map[string]time.Time{}
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		i := strings.LastIndex(n, "-")
		if i <= 0 || !strings.HasSuffix(n, ".pf") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if k := n[:i]; fi.ModTime().After(out[k]) {
			out[k] = fi.ModTime()
		}
	}
	return out
}

// lastRun es la última vez que se ejecutó algún programa de la carpeta.
func lastRun(n *dnode, pf map[string]time.Time) (t time.Time, hasExe bool) {
	for _, e := range n.exes {
		hasExe = true
		if x := pf[e]; x.After(t) {
			t = x
		}
	}
	for _, k := range n.kids {
		kt, kh := lastRun(k, pf)
		hasExe = hasExe || kh
		if kt.After(t) {
			t = kt
		}
	}
	return t, hasExe
}

func (s *scanner) idleFolders(root *dnode) {
	pf := s.prefetch()
	var visit func(n *dnode)
	visit = func(n *dnode) {
		if n.aSize < IdleFolder || n.flags&(fRegen|fInRegen|fTool) != 0 {
			return
		}
		if s.container(n) {
			for _, k := range n.kids {
				visit(k)
			}
			return
		}
		if s.now.Sub(n.aMaxT) < IdleAge {
			for _, k := range n.kids {
				visit(k)
			}
			return
		}
		run, hasExe := lastRun(n, pf)
		if hasExe && pf != nil && s.now.Sub(run) < IdleAge {
			return // sus programas se usan: no está abandonada
		}
		last := n.aMaxT
		if run.After(last) {
			last = run
		}
		it := Item{ID: CatIdle + ":" + strings.ToLower(n.path), Label: wpath.Base(n.path), Path: n.path, Detail: wpath.Dir(n.path),
			Bytes: n.aSize, Files: n.aFiles, LastUsed: last, Owner: s.owner(n.path), Activity: hist16(n.aHist), Personal: true,
			TooBigForBin: s.tooBig(n.aSize), Op: Op{Kind: OpDir, Path: n.path, ModTime: n.aMaxT}}
		if n.flags&fProgram != 0 {
			// Una carpeta de programa solo se propone si es de un programa
			// instalado y Windows sabe cuándo se usó: se desinstala, no se borra.
			if pf == nil {
				return
			}
			name := ""
			for _, p := range s.opts.Programs {
				if p.Dir != "" && wpath.HasPrefix(p.Dir, n.path) {
					name = p.Name
					break
				}
			}
			if name == "" {
				return
			}
			it.Program = name
			it.Suggest, it.Reason, it.Actions = SuggestFolder(FolderFacts{Program: name})
			it.Personal = false
			s.add(CatIdle, it)
			return
		}
		facts := FolderFacts{Path: n.path, Size: n.aSize, LastUsed: last, MediaBytes: n.aMedia, ZipBytes: n.aZip,
			CanMove: s.canMove(n.aSize), CanCompress: s.canCompress()}
		it.Suggest, it.Reason, it.Actions = SuggestFolder(facts)
		if contains(it.Actions, ActCompress) && n.aSize > 0 {
			it.Ratio = 0.4 * float64(n.aZip) / float64(n.aSize)
		}
		if hasExe {
			it.Suggest, it.Reason = ActKeep, "Tiene programas (.exe): comprueba qué es antes de tocarla"
		}
		s.add(CatIdle, it)
	}
	visit(root)
}

// ---------------------------------------------------------------------------
// Duplicados

// HashFile calcula el SHA-256 de un archivo.
func HashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// partialHash resume el principio y el final (descarta rápido los que solo
// coinciden en tamaño).
func partialHash(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	h.Write(buf[:n])
	if size > int64(2*len(buf)) {
		if _, err := f.Seek(-int64(len(buf)), io.SeekEnd); err != nil {
			return "", err
		}
		n, err = io.ReadFull(f, buf)
		if err != nil && err != io.ErrUnexpectedEOF {
			return "", err
		}
		h.Write(buf[:n])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *scanner) duplicates(recs []fileRec) {
	bySize := map[int64][]fileRec{}
	for _, r := range recs {
		if !dupCandidate(r) {
			continue
		}
		bySize[r.size] = append(bySize[r.size], r)
	}
	var groups [][]fileRec
	for _, g := range bySize {
		if len(g) > 1 {
			groups = append(groups, g)
		}
	}
	// Primero los grupos que más liberarían.
	sort.Slice(groups, func(i, j int) bool {
		return groups[i][0].size*int64(len(groups[i])-1) > groups[j][0].size*int64(len(groups[j])-1)
	})
	start := time.Now()
	var hashed int64
	cut := false
	for _, g := range groups {
		if s.ctx.Err() != nil {
			return
		}
		if hashed > dupHashBudget || time.Since(start) > dupTimeBudget {
			cut = true
			break
		}
		// Fuera los enlaces duros (son el mismo archivo).
		var ok []fileRec
		for _, r := range g {
			if links, _, err := fileIdentity(r.path); err == nil && links == 1 {
				ok = append(ok, r)
			}
		}
		if len(ok) < 2 {
			continue
		}
		byPart := map[string][]fileRec{}
		for _, r := range ok {
			s.path.Store(r.path)
			if h, err := partialHash(r.path, r.size); err == nil {
				byPart[h] = append(byPart[h], r)
			}
		}
		for _, pg := range byPart {
			if len(pg) < 2 {
				continue
			}
			byFull := map[string][]fileRec{}
			for _, r := range pg {
				s.path.Store(r.path)
				h, err := HashFile(s.ctx, r.path)
				hashed += r.size
				if err == nil {
					byFull[h] = append(byFull[h], r)
				}
			}
			for h, fg := range byFull {
				if len(fg) < 2 {
					continue
				}
				paths := make([]string, len(fg))
				created := make([]time.Time, len(fg))
				for i, r := range fg {
					paths[i], created[i] = r.path, r.ctime
				}
				keep := ChooseKeeper(paths, created)
				for i, r := range fg {
					if i == keep {
						continue
					}
					sug, why := ActDelete, "Copia idéntica: se conserva "+paths[keep]
					if !LooseCopy(r.path) {
						sug, why = ActKeep, "Copia idéntica de "+paths[keep]+", pero dentro de una carpeta organizada: algo puede usarla por su ruta"
					}
					it := Item{ID: CatDuplicates + ":" + strings.ToLower(r.path), Label: wpath.Base(r.path), Path: r.path,
						Detail: "Igual que " + paths[keep], Bytes: r.alloc, Files: 1, LastUsed: r.lu, Owner: s.owner(r.path),
						Suggest: sug, Reason: why, Actions: []Action{ActDelete},
						Personal: true, TooBigForBin: s.tooBig(r.alloc),
						Op: Op{Kind: OpFile, Path: r.path, Size: r.size, ModTime: r.mtime, Keep: paths[keep], Hash: h}}
					s.add(CatDuplicates, it)
				}
			}
		}
	}
	if cut {
		s.warn("Duplicados: por tiempo, solo se han comprobado los más grandes.")
	}
}
