//go:build windows

package space

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

type cleaner struct {
	// ctx se cancela al pulsar Cancelar: solo se usa en lo que se puede
	// cortar sin dejar nada a medias (medir antes de tocar, comprobar,
	// copiar). hold no se cancela nunca: lo que borra o cambia algo
	// termina el elemento en curso.
	ctx    context.Context
	hold   context.Context
	env    Env
	vol    Volume
	dry    bool
	log    func(ok bool, msg string)
	binCap int64
	now    time.Time
	res    *Result
	binHit bool
	// binLeft es lo que aún cabe en la Papelera (se mide al enviar lo
	// primero, después de vaciarla si estaba en el plan); binKnown, si ya
	// se ha medido.
	binLeft  int64
	binKnown bool
	// elevated: con permisos de administrador (sin ellos, las Papeleras de
	// otras cuentas no se pueden leer, y el análisis tampoco las cuenta).
	elevated bool
}

// outcome es lo que ha hecho un elemento.
type outcome struct {
	bytes, toBin, moved int64
	files               int
	inUse               int
	pending             []string
}

// Clean ejecuta el plan. Cada elemento se vuelve a validar con CheckOp y se
// comprueba que no ha cambiado desde el análisis; lo que no cumple, se
// salta. Lo liberado de verdad se mide con el espacio libre del disco.
func Clean(ctx context.Context, plan Plan, opts CleanOptions) Result {
	return cleanWith(ctx, plan, opts, NewEnv())
}

func cleanWith(ctx context.Context, plan Plan, opts CleanOptions, env Env) Result {
	res := Result{}
	log := opts.Log
	if log == nil {
		log = func(bool, string) {}
	}
	vol, err := VolumeInfo(plan.Volume.Root)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("No se puede leer %s: %v", plan.Volume.Root, err))
		log(false, res.Errors[0])
		return res
	}
	c := &cleaner{ctx: ctx, hold: context.WithoutCancel(ctx), env: env, vol: vol, dry: opts.Dry, log: log, binCap: BinCapacity(vol), now: time.Now(), res: &res,
		elevated: winutil.IsElevated()}
	before, _ := FreeSpace(vol.Root)
	steps := map[string]int{}
	for i, pi := range plan.Items {
		name := StepName(pi)
		si, ok := steps[name]
		if !ok {
			si = len(res.Steps)
			steps[name] = si
			res.Steps = append(res.Steps, StepResult{Name: name})
		}
		if opts.Item != nil {
			opts.Item(i)
		}
		if ctx.Err() != nil {
			res.Skipped = append(res.Skipped, label(pi)+": cancelado")
			continue
		}
		out, err := c.do(pi)
		st := &res.Steps[si]
		if err != nil {
			var sk skipErr
			if errors.Is(err, context.Canceled) {
				// Se ha cortado antes de tocar nada (al comprobar o copiar).
				res.Skipped = append(res.Skipped, label(pi)+": cancelado, no se ha tocado")
				log(false, "✗ Cancelado: "+label(pi)+" (no se ha tocado)")
			} else if errors.As(err, &sk) {
				res.Skipped = append(res.Skipped, label(pi)+": "+sk.Error())
				log(false, "✗ No se toca "+label(pi)+": "+sk.Error())
			} else {
				res.Errors = append(res.Errors, label(pi)+": "+err.Error())
				log(false, "✗ "+label(pi)+": "+err.Error())
			}
			st.Errors++
		}
		st.Bytes += out.bytes + out.toBin + out.moved
		st.Files += out.files
		res.Counted += out.bytes + out.moved
		res.ToBin += out.toBin
		res.Moved += out.moved
		if catalog[pi.Category].InDocker {
			res.InDocker += out.bytes
		}
		res.Files += out.files
		res.Pending = append(res.Pending, out.pending...)
		if err == nil {
			msg := describe(pi, out, c.dry)
			if out.inUse > 0 {
				msg += fmt.Sprintf(" (%d en uso, se dejan)", out.inUse)
			}
			log(true, "✓ "+msg)
		}
	}
	if opts.Item != nil {
		opts.Item(len(plan.Items))
	}
	if c.binHit && !c.dry {
		updateBinIcon()
	}
	if after, err := FreeSpace(vol.Root); err == nil && !c.dry {
		res.Freed = after - before
	}
	return res
}

func describe(pi PlanItem, o outcome, dry bool) string {
	verb := map[Action]string{ActDelete: "Borrado", ActMove: "Movido", ActCompress: "Comprimido"}[pi.Action]
	if pi.Recycle {
		verb = "A la Papelera"
	}
	if dry {
		verb = "Se " + map[Action]string{ActDelete: "borraría", ActMove: "movería", ActCompress: "comprimiría"}[pi.Action]
		if pi.Recycle {
			verb = "Iría a la Papelera"
		}
	}
	n := o.bytes + o.toBin + o.moved
	s := fmt.Sprintf("%s %s — %s", verb, label(pi), fmtBytes(n))
	if o.files > 1 {
		s += fmt.Sprintf(" en %d archivos", o.files)
	}
	return s
}

// skipErr es un elemento que no se ha tocado a propósito.
type skipErr struct{ msg string }

func (e skipErr) Error() string { return e.msg }

func skip(format string, a ...any) error { return skipErr{fmt.Sprintf(format, a...)} }

func (c *cleaner) do(pi PlanItem) (outcome, error) {
	op := pi.Item.Op
	if err := CheckOp(op, c.env, c.vol); err != nil {
		return outcome{}, skip("%v", err)
	}
	if !contains([]Action{ActDelete, ActMove, ActCompress}, pi.Action) {
		return outcome{}, skip("acción no válida: %s", pi.Action)
	}
	if pi.Action != ActDelete && op.Kind != OpFile && op.Kind != OpDir {
		return outcome{}, skip("solo se puede borrar")
	}
	switch op.Kind {
	case OpContents, OpFiles:
		return c.location(op)
	case OpRecycleBin:
		return c.emptyBin()
	case OpFile:
		return c.file(pi)
	case OpDir:
		return c.dir(pi)
	case OpCommand:
		if c.dry && isDockerCommand(op.Command) && op.Command != CmdDockerCompact {
			// Docker solo dice lo que libera al hacerlo: se cuenta lo
			// estimado en el análisis.
			return outcome{bytes: pi.Item.Bytes}, nil
		}
		out, err := c.command(op)
		if err == nil && op.Command == CmdDockerImage {
			// «docker image rm» no dice cuánto libera: lo del análisis.
			out.bytes = pi.Item.Bytes
		}
		return out, err
	}
	return outcome{}, skip("limpieza desconocida")
}

// ---------------------------------------------------------------------------

// work es el contexto de lo que se hace en un elemento: al simular se puede
// cortar en cualquier momento; de verdad, se termina el elemento.
func (c *cleaner) work() context.Context {
	if c.dry {
		return c.ctx
	}
	return c.hold
}

func (c *cleaner) act() func(string) error {
	if c.dry {
		return nil
	}
	return removeFile
}

func (c *cleaner) location(op Op) (outcome, error) {
	// Si la app de esta caché se ha abierto entretanto, no se toca.
	for _, l := range Locations() {
		if l.Kind != op.Kind || !strings.EqualFold(l.Pattern, op.Pattern) {
			continue
		}
		for _, pat := range l.Expand(c.env) {
			if !matchPattern(op.Path, pat) {
				continue
			}
			run := runningProcs()
			for _, p := range l.Procs {
				if run[p] {
					return outcome{}, skip("%s está abierto", l.App)
				}
			}
		}
	}
	if isReparse(op.Path) {
		return outcome{}, skip("es un enlace")
	}
	var r sweepResult
	rule := sweepRule{MinAge: op.MinAge, Pattern: op.Pattern, Recursive: op.Kind == OpContents, RemoveDirs: op.Kind == OpContents}
	if op.Kind == OpFiles {
		for _, l := range Locations() {
			if l.Kind == OpFiles && strings.EqualFold(l.Pattern, op.Pattern) && l.Recursive {
				for _, pat := range l.Expand(c.env) {
					if matchPattern(op.Path, pat) {
						rule.Recursive = true
					}
				}
			}
		}
	}
	sweep(c.work(), op.Path, rule, c.vol.Cluster, c.now, c.act(), &r)
	o := outcome{bytes: r.Bytes, files: r.Files, inUse: r.InUse}
	if len(r.Errs) > 0 && r.Files == 0 {
		return o, errors.New(r.Errs[0])
	}
	return o, nil
}

func (c *cleaner) emptyBin() (outcome, error) {
	var o outcome
	failed := 0
	var firstErr error
	fails := func(err error) {
		failed++
		if firstErr == nil {
			firstErr = err
		}
	}
	for _, d := range binDirs(c.vol.Root) {
		ents, err := os.ReadDir(d)
		if err != nil {
			if c.elevated || !errors.Is(err, fs.ErrPermission) {
				fails(err)
			}
			continue
		}
		for _, e := range ents {
			if binSkip[strings.ToLower(e.Name())] {
				continue
			}
			p := join(d, e.Name())
			var r sweepResult
			if e.IsDir() {
				r = treeInfo(c.work(), p, c.vol.Cluster)
			} else if fi, err := e.Info(); err == nil {
				attrs, _, _, _ := attrsOf(fi)
				r.Bytes, r.Files = allocated(p, fi.Size(), attrs, c.vol.Cluster), 1
			}
			if !c.dry {
				pend, err := winutil.ForceRemoveAll(p)
				if err != nil {
					fails(err)
					continue
				}
				o.pending = append(o.pending, pend...)
				c.binHit = true
			}
			o.bytes += r.Bytes
			if strings.HasPrefix(e.Name(), "$R") || strings.HasPrefix(e.Name(), "$r") {
				o.files += max(1, r.Files)
			}
		}
	}
	if failed > 0 {
		return o, fmt.Errorf("no se ha vaciado del todo: %d elementos no se pudieron borrar (%v)", failed, firstErr)
	}
	return o, nil
}

// binUsage es lo que ocupa la Papelera del disco (de todas las cuentas).
func binUsage(ctx context.Context, root string, cluster int64) int64 {
	var n int64
	for _, d := range binDirs(root) {
		var r sweepResult
		sweep(ctx, d, sweepRule{Recursive: true, Skip: binSkip}, cluster, time.Now(), nil, &r)
		n += r.Bytes
	}
	return n
}

// reserveBin aparta sitio en la Papelera para n bytes. Windows, al llenarse,
// borra para siempre lo más antiguo que tenga (incluido lo que se acaba de
// enviar), así que lo que no cabe con lo que ya hay se salta: no se borra
// definitivamente sin haberlo elegido.
func (c *cleaner) reserveBin(n int64) error {
	if !c.binKnown {
		c.binKnown = true
		// Sin cortar: una medida a medias dejaría sitio de más.
		c.binLeft = c.binCap/10*9 - binUsage(c.hold, c.vol.Root, c.vol.Cluster)
	}
	if c.binCap <= 0 || n > c.binLeft {
		return skip("no cabe en la Papelera con lo que ya tiene: vacíala o elige «Definitivo» (no se borra definitivamente sin pedirlo)")
	}
	c.binLeft -= n
	return nil
}

// ---------------------------------------------------------------------------
// Archivos y carpetas del usuario

// sameFile comprueba que el archivo sigue como en el análisis.
func sameFile(path string, size int64, mod time.Time) (fs.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, skip("ya no existe")
		}
		return nil, err
	}
	if fi.IsDir() || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return nil, skip("ya no es un archivo normal")
	}
	if fi.Size() != size {
		return nil, skip("%s", errChanged)
	}
	if !mod.IsZero() {
		if d := fi.ModTime().Sub(mod); d > 2*time.Second || d < -2*time.Second {
			return nil, skip("%s", errChanged)
		}
	}
	return fi, nil
}

func (c *cleaner) file(pi PlanItem) (outcome, error) {
	op := pi.Item.Op
	fi, err := sameFile(op.Path, op.Size, op.ModTime)
	if err != nil {
		return outcome{}, err
	}
	links, _, err := fileIdentity(op.Path)
	if err != nil {
		return outcome{}, skip("no se puede abrir: %v", err)
	}
	if links > 1 {
		return outcome{}, skip("tiene enlaces duros: borrarlo no libera espacio")
	}
	attrs, _, _, _ := attrsOf(fi)
	alloc := allocated(op.Path, fi.Size(), attrs, c.vol.Cluster)
	if op.Keep != "" {
		// Duplicado: la copia que se conserva tiene que seguir ahí y ser
		// idéntica, byte a byte.
		kfi, err := os.Lstat(op.Keep)
		if err != nil || kfi.IsDir() || kfi.Size() != op.Size {
			return outcome{}, skip("la copia que se conserva (%s) ya no está o ha cambiado", op.Keep)
		}
		if _, kid, err := fileIdentity(op.Keep); err == nil {
			if _, id, err := fileIdentity(op.Path); err == nil && id == kid {
				return outcome{}, skip("es el mismo archivo que la copia que se conserva")
			}
		}
		if !c.dry {
			for _, p := range []string{op.Keep, op.Path} {
				h, err := HashFile(c.ctx, p)
				if err != nil && c.ctx.Err() != nil {
					return outcome{}, c.ctx.Err()
				}
				if err != nil {
					return outcome{}, skip("no se puede comprobar %s: %v", p, err)
				}
				if h != op.Hash {
					return outcome{}, skip("%s ya no es idéntico", p)
				}
			}
		}
	}
	switch pi.Action {
	case ActDelete:
		if pi.Recycle {
			if err := c.reserveBin(alloc); err != nil {
				return outcome{}, err
			}
			if !c.dry {
				if err := recycle(op.Path); err != nil {
					return outcome{}, err
				}
				c.binHit = true
			}
			return outcome{toBin: alloc, files: 1}, nil
		}
		if !c.dry {
			if err := removeFile(op.Path); err != nil {
				return outcome{}, err
			}
		}
		return outcome{bytes: alloc, files: 1}, nil
	case ActMove:
		if _, err := c.moveFile(op.Path, pi.Dest, fi); err != nil {
			return outcome{}, err
		}
		return outcome{moved: alloc, files: 1}, nil
	case ActCompress:
		freed, err := c.compress(op.Path, false, alloc, itemBytes(pi.Item, ActCompress))
		return outcome{bytes: freed, files: 1}, err
	}
	return outcome{}, skip("acción no válida")
}

func (c *cleaner) dir(pi PlanItem) (outcome, error) {
	op := pi.Item.Op
	fi, err := os.Lstat(op.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return outcome{}, skip("ya no existe")
		}
		return outcome{}, err
	}
	if !fi.IsDir() || isReparse(op.Path) {
		return outcome{}, skip("ya no es una carpeta normal")
	}
	info := treeInfo(c.ctx, op.Path, c.vol.Cluster)
	if c.ctx.Err() != nil {
		return outcome{}, c.ctx.Err()
	}
	// Windows.old es de Windows: hay que tomar posesión para borrarla.
	if c.env.Roots.SystemDrive != "" && wpath.Equal(op.Path, wpath.Join(c.env.Roots.SystemDrive, "Windows.old")) {
		o := outcome{bytes: info.Bytes, files: info.Files}
		if !c.dry {
			pend, err := winutil.ForceRemoveAll(op.Path)
			o.pending = pend
			if err != nil {
				return o, err
			}
		}
		return o, nil
	}
	// Si se ha tocado algo dentro desde el análisis, no se toca.
	if !op.ModTime.IsZero() && info.Latest.After(op.ModTime.Add(2*time.Second)) {
		return outcome{}, skip("ha cambiado algo dentro desde el análisis")
	}
	switch pi.Action {
	case ActDelete:
		if pi.Recycle {
			if err := c.reserveBin(info.Bytes); err != nil {
				return outcome{}, err
			}
			if !c.dry {
				if err := recycle(op.Path); err != nil {
					return outcome{}, err
				}
				c.binHit = true
			}
			return outcome{toBin: info.Bytes, files: info.Files}, nil
		}
		if c.dry {
			return outcome{bytes: info.Bytes, files: info.Files}, nil
		}
		var r sweepResult
		empty := sweep(c.hold, op.Path, sweepRule{Recursive: true, RemoveDirs: true, RemoveLinks: true}, c.vol.Cluster, c.now, removeFile, &r)
		o := outcome{bytes: r.Bytes, files: r.Files, inUse: r.InUse}
		if empty {
			if err := os.Remove(op.Path); err != nil {
				return o, err
			}
		} else if r.InUse == 0 && len(r.Errs) > 0 {
			return o, errors.New(r.Errs[0])
		}
		return o, nil
	case ActMove:
		if err := c.moveDir(op.Path, pi.Dest, info); err != nil {
			return outcome{}, err
		}
		return outcome{moved: info.Bytes, files: info.Files}, nil
	case ActCompress:
		freed, err := c.compress(op.Path, true, info.Bytes, itemBytes(pi.Item, ActCompress))
		return outcome{bytes: freed, files: info.Files}, err
	}
	return outcome{}, skip("acción no válida")
}

// ---------------------------------------------------------------------------
// Mover a otro disco

// destFor es dónde queda en el otro disco: «D:\Movido desde C\Users\…».
func (c *cleaner) destFor(src, dest string) (string, error) {
	if !wpath.IsAbs(dest) || len(wpath.Split(dest)) != 1 {
		return "", skip("destino no válido: %q", dest)
	}
	if wpath.Equal(dest, c.vol.Root) {
		return "", skip("el destino es el mismo disco")
	}
	rel, ok := wpath.Rel(src, c.vol.Root)
	if !ok || rel == "" {
		return "", skip("ruta no válida")
	}
	return join(wpath.Norm(dest), "Movido desde "+strings.TrimSuffix(c.vol.Letter(), ":")+`\`+rel), nil
}

func (c *cleaner) checkRoom(dest string, n int64) error {
	free, err := FreeSpace(dest)
	if err != nil {
		return skip("no se puede leer %s: %v", dest, err)
	}
	if free < n+1<<30 {
		return skip("no hay sitio en %s (%s libres)", dest, fmtBytes(free))
	}
	return nil
}

func (c *cleaner) moveFile(src, dest string, fi fs.FileInfo) (string, error) {
	dst, err := c.destFor(src, dest)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(dst); err == nil {
		return "", skip("ya existe %s", dst)
	}
	if err := c.checkRoom(dest, fi.Size()); err != nil {
		return "", err
	}
	if c.dry {
		return dst, nil
	}
	if err := os.MkdirAll(wpath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := copyVerified(c.ctx, src, dst, fi); err != nil {
		return "", err
	}
	if !unchanged(src, fi) {
		return dst, fmt.Errorf("copiado a %s, pero el original cambió mientras se copiaba: se dejan los dos", dst)
	}
	if err := removeFile(src); err != nil {
		return dst, fmt.Errorf("copiado a %s, pero no se pudo borrar el original: %v", dst, err)
	}
	return dst, nil
}

// copyVerified copia un archivo, comprueba la copia byte a byte (SHA-256) y
// conserva su fecha. Si algo falla, no deja la copia a medias.
func copyVerified(ctx context.Context, src, dst string, fi fs.FileInfo) (err error) {
	if _, err := os.Lstat(dst); err == nil {
		return skip("ya existe %s", dst)
	}
	tmp := dst + ".appguard-tmp"
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	if _, err = io.Copy(io.MultiWriter(out, h), &ctxReader{ctx, in}); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	want := hex.EncodeToString(h.Sum(nil))
	got, err := HashFile(ctx, tmp)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("la copia no coincide con el original")
	}
	if err = renameNoReplace(tmp, dst); err != nil {
		return err
	}
	_ = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	return nil
}

// renameNoReplace renombra sin sustituir nunca un archivo que ya exista.
func renameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(f, t, 0)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (c *cleaner) moveDir(src, dest string, info sweepResult) error {
	dst, err := c.destFor(src, dest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return skip("ya existe %s", dst)
	}
	if err := c.checkRoom(dest, info.Bytes); err != nil {
		return err
	}
	// Una carpeta con enlaces o uniones dentro no se mueve (no se sabe a
	// dónde apuntan después).
	files, dirs, links := listTree(src)
	if links {
		return skip("tiene enlaces o carpetas sin acceso dentro")
	}
	if c.dry {
		return nil
	}
	return moveTree(c.ctx, src, dst, files, dirs)
}

// treeFile es un archivo de una carpeta listada con listTree.
type treeFile struct {
	path string
	fi   fs.FileInfo
}

// listTree lista una carpeta sin seguir enlaces: sus archivos y sus
// subcarpetas (cada una antes que las que tiene dentro). links indica que
// dentro hay enlaces, uniones, algo que no es un archivo normal o carpetas
// que no se pueden leer.
func listTree(root string) (files []treeFile, dirs []string, links bool) {
	var walk func(dir string)
	walk = func(dir string) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			links = true
			return
		}
		for _, e := range ents {
			p := join(dir, e.Name())
			if isReparse(p) {
				links = true
				continue
			}
			if e.IsDir() {
				dirs = append(dirs, p)
				walk(p)
				continue
			}
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() {
				links = true
				continue
			}
			files = append(files, treeFile{p, fi})
		}
	}
	walk(root)
	return files, dirs, links
}

// unchanged indica que el archivo sigue exactamente como estaba (mismo
// tamaño y misma fecha de modificación).
func unchanged(path string, was fs.FileInfo) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == was.Size() && fi.ModTime().Equal(was.ModTime())
}

// afterCopy, solo en las pruebas, se llama entre la copia y el borrado.
var afterCopy func()

// moveTree copia la carpeta src a dst comprobando cada archivo y luego borra
// del original solo lo que se ha copiado y no ha cambiado desde entonces:
// lo que aparezca o cambie mientras tanto se queda donde estaba. Si la copia
// falla o se cancela, se quita lo copiado y el original no se toca.
func moveTree(ctx context.Context, src, dst string, files []treeFile, dirs []string) error {
	created := dst
	for wpath.Dir(created) != "" {
		if _, err := os.Lstat(wpath.Dir(created)); err == nil {
			break
		}
		created = wpath.Dir(created)
	}
	fail := func(err error) error {
		os.RemoveAll(created)
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fail(err)
	}
	for _, d := range dirs {
		rel, _ := wpath.Rel(d, src)
		if err := os.MkdirAll(join(dst, rel), 0o755); err != nil {
			return fail(err)
		}
	}
	copied := make([]treeFile, 0, len(files))
	for _, f := range files {
		rel, _ := wpath.Rel(f.path, src)
		to := join(dst, rel)
		fi, err := os.Lstat(f.path)
		if err != nil {
			return fail(err)
		}
		if err := os.MkdirAll(wpath.Dir(to), 0o755); err != nil {
			return fail(err)
		}
		if err := copyVerified(ctx, f.path, to, fi); err != nil {
			return fail(fmt.Errorf("%s: %w", f.path, err))
		}
		copied = append(copied, treeFile{f.path, fi})
	}
	if afterCopy != nil {
		afterCopy()
	}
	// Todo copiado y comprobado: se borra del original lo copiado que sigue
	// igual, y luego las carpetas que hayan quedado vacías.
	kept := 0
	for _, f := range copied {
		if !unchanged(f.path, f.fi) || removeFile(f.path) != nil {
			kept++
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // solo se quita si está vacía
	}
	if err := os.Remove(src); err != nil {
		if kept > 0 {
			return fmt.Errorf("copiado a %s; %d archivos del original se dejan en su sitio (en uso o cambiados mientras se copiaba)", dst, kept)
		}
		return fmt.Errorf("copiado a %s, pero en %s ha aparecido algo nuevo mientras se copiaba: se deja ahí", dst, src)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Comprimir (compresión NTFS: se siguen abriendo igual)

// compress comprime con NTFS y devuelve lo liberado (medido); al simular,
// lo estimado en el análisis (est).
func (c *cleaner) compress(path string, dir bool, before, est int64) (int64, error) {
	if !strings.EqualFold(c.vol.FS, "NTFS") {
		return 0, skip("el disco no es NTFS")
	}
	// compact /s recorre la carpeta entera: con enlaces o uniones dentro
	// podría comprimir archivos de fuera (de un programa, por ejemplo).
	if dir {
		if _, _, links := listTree(path); links {
			return 0, skip("tiene enlaces o carpetas sin acceso dentro: no se comprime")
		}
	}
	if c.dry {
		return est, nil
	}
	exe := winutil.System32("compact.exe")
	var cmd *exec.Cmd
	if dir {
		cmd = exec.CommandContext(c.hold, exe, "/c", "/s", "/a", "/i", "/q")
		cmd.Dir = path
	} else {
		cmd = exec.CommandContext(c.hold, exe, "/c", "/a", "/i", "/q", wpath.Base(path))
		cmd.Dir = wpath.Dir(path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	_ = cmd.Run() // compact devuelve error si algún archivo estaba en uso; se mide el resultado
	var after int64
	if dir {
		after = treeInfo(c.hold, path, c.vol.Cluster).Bytes
	} else if n, err := compressedSize(path); err == nil {
		after = roundCluster(n, c.vol.Cluster)
	} else {
		return 0, err
	}
	if after >= before {
		return 0, nil
	}
	return before - after, nil
}

// ---------------------------------------------------------------------------
// Órdenes

var reclaimedRe = regexp.MustCompile(`(?i)Total reclaimed space:\s*([0-9.]+\s*[kKMGTP]?i?B)`)

func (c *cleaner) command(op Op) (outcome, error) {
	logf := func(s string) { c.log(true, s) }
	switch op.Command {
	case CmdDockerBuildCache, CmdDockerDangling, CmdDockerImage, CmdDockerContainers, CmdDockerVolume:
		if c.dry {
			return outcome{}, nil
		}
		out, err := runDockerCommand(c.hold, op)
		if err != nil {
			return outcome{}, err
		}
		var n int64
		if m := reclaimedRe.FindStringSubmatch(out); m != nil {
			n, _ = ParseDockerSize(strings.ReplaceAll(m[1], " ", ""))
		}
		return outcome{bytes: n}, nil
	case CmdDockerCompact:
		n, err := compactDockerDisk(c.work(), op.Arg, c.dry, logf)
		return outcome{bytes: n}, err
	case CmdDeliveryOpt:
		dir := wpath.Join(c.env.Roots.SystemRoot, `ServiceProfiles\NetworkService\AppData\Local\Microsoft\Windows\DeliveryOptimization\Cache`)
		b := treeInfo(c.hold, dir, c.vol.Cluster).Bytes
		if c.dry {
			return outcome{bytes: b}, nil
		}
		if _, err := winutil.PowerShell(5*time.Minute, "Delete-DeliveryOptimizationCache -Force"); err != nil {
			return outcome{}, err
		}
		a := treeInfo(c.hold, dir, c.vol.Cluster).Bytes
		return outcome{bytes: max(0, b-a)}, nil
	case CmdComponentCleanup:
		if c.dry {
			return outcome{}, nil
		}
		logf("Limpiando componentes de Windows (DISM): puede tardar varios minutos…")
		before, _ := FreeSpace(c.vol.Root)
		if _, err := winutil.Run(90*time.Minute, winutil.System32("Dism.exe"), "/Online", "/Cleanup-Image", "/StartComponentCleanup", "/NoRestart"); err != nil {
			return outcome{}, fmt.Errorf("DISM: %v", firstLine(err.Error()))
		}
		after, _ := FreeSpace(c.vol.Root)
		return outcome{bytes: max(0, after-before)}, nil
	case CmdHibernateOff:
		hib := join(c.vol.Root, "hiberfil.sys")
		var b int64
		if ents, err := os.ReadDir(c.vol.Root); err == nil {
			for _, e := range ents {
				if strings.EqualFold(e.Name(), "hiberfil.sys") {
					if fi, err := e.Info(); err == nil {
						b = roundCluster(fi.Size(), c.vol.Cluster)
					}
				}
			}
		}
		if c.dry {
			return outcome{bytes: b}, nil
		}
		if _, err := winutil.Run(time.Minute, winutil.System32("powercfg.exe"), "/hibernate", "off"); err != nil {
			return outcome{}, err
		}
		if _, err := os.Lstat(hib); err == nil {
			return outcome{}, errors.New("hiberfil.sys sigue ahí")
		}
		return outcome{bytes: b}, nil
	case CmdRestorePoints:
		ri, err := readRestorePoints(c.vol.Letter())
		if err != nil {
			return outcome{}, err
		}
		if len(ri.Points) < 2 {
			return outcome{}, skip("solo hay un punto de restauración")
		}
		est := ri.Used / int64(len(ri.Points)) * int64(len(ri.Points)-1)
		if c.dry {
			return outcome{bytes: est}, nil
		}
		last := ri.Points[0].Seq
		for _, p := range ri.Points {
			if p.Seq > last {
				last = p.Seq
			}
		}
		n := 0
		for _, p := range ri.Points {
			if p.Seq == last {
				continue
			}
			if err := removeRestorePoint(p.Seq); err != nil {
				return outcome{files: n}, err
			}
			n++
		}
		after, err := readRestorePoints(c.vol.Letter())
		freed := est
		if err == nil {
			freed = max(0, ri.Used-after.Used)
		}
		return outcome{bytes: freed, files: n}, nil
	}
	return outcome{}, skip("orden desconocida")
}
