//go:build windows

package space

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"appguard/internal/safety"
	"appguard/internal/wpath"
)

func write(t *testing.T, p string, data string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if age > 0 {
		old := time.Now().Add(-age)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no se puede crear una unión: %v %s", err, out)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// Las fechas de creación de un archivo recién creado son de ahora: para
// probar la antigüedad se usa una regla sin edad mínima o archivos nuevos.
func TestSweepNeverFollowsLinks(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "cache")
	target := filepath.Join(tmp, "importante")
	write(t, filepath.Join(target, "datos.txt"), "no tocar", 0)
	write(t, filepath.Join(dir, "a.bin"), strings.Repeat("x", 5000), 0)
	write(t, filepath.Join(dir, "sub", "b.bin"), strings.Repeat("y", 5000), 0)
	junction(t, filepath.Join(dir, "enlace"), target)

	var r sweepResult
	empty := sweep(context.Background(), dir, sweepRule{Recursive: true, RemoveDirs: true}, 4096, time.Now(), removeFile, &r)
	if empty {
		t.Error("con el enlace dentro la carpeta no queda vacía")
	}
	if r.Files != 2 || exists(filepath.Join(dir, "a.bin")) || exists(filepath.Join(dir, "sub")) {
		t.Errorf("debería borrar a.bin y sub: %+v", r)
	}
	if !exists(filepath.Join(dir, "enlace")) || !exists(filepath.Join(target, "datos.txt")) {
		t.Fatal("el enlace y su destino deben seguir ahí")
	}
	r = sweepResult{}
	if !sweep(context.Background(), dir, sweepRule{Recursive: true, RemoveDirs: true, RemoveLinks: true}, 4096, time.Now(), removeFile, &r) {
		t.Error("quitando el enlace la carpeta debería quedar vacía")
	}
	if exists(filepath.Join(dir, "enlace")) {
		t.Error("el enlace debería haberse quitado")
	}
	if !exists(filepath.Join(target, "datos.txt")) {
		t.Fatal("¡se ha borrado el destino del enlace!")
	}
}

func TestSweepAgeAndPattern(t *testing.T) {
	tmp := t.TempDir()
	write(t, filepath.Join(tmp, "thumbcache_1.db"), "x", 0)
	write(t, filepath.Join(tmp, "iconcache_1.db"), "x", 0)
	var r sweepResult
	sweep(context.Background(), tmp, sweepRule{Pattern: "thumbcache_*.db"}, 4096, time.Now(), nil, &r)
	if r.Files != 1 {
		t.Errorf("patrón: %+v", r)
	}
	r = sweepResult{}
	sweep(context.Background(), tmp, sweepRule{MinAge: day}, 4096, time.Now(), removeFile, &r)
	if r.Files != 0 || !exists(filepath.Join(tmp, "iconcache_1.db")) {
		t.Errorf("no debe borrar archivos recientes: %+v", r)
	}
}

// fakeEnv crea un perfil de usuario de mentira dentro de tmp.
func fakeEnv(t *testing.T, tmp string) (Env, string) {
	prof := filepath.Join(tmp, "Users", "ana")
	if err := os.MkdirAll(prof, 0o755); err != nil {
		t.Fatal(err)
	}
	r := safety.DefaultRoots()
	r.SystemDrive = wpath.Norm(filepath.VolumeName(tmp) + `\`)
	r.UsersDir = filepath.Join(tmp, "Users")
	r.Profiles = []string{prof}
	return Env{Roots: r, Profiles: []Profile{{Dir: prof, Name: "ana"}}}, prof
}

func planFor(tmp string, items ...PlanItem) Plan {
	return Plan{Volume: Volume{Root: wpath.Norm(filepath.VolumeName(tmp) + `\`)}, Items: items}
}

func TestCleanDirChecksChanges(t *testing.T) {
	tmp := t.TempDir()
	env, prof := fakeEnv(t, tmp)
	old := filepath.Join(prof, "Documents", "Viejo")
	write(t, filepath.Join(old, "a.bin"), strings.Repeat("a", 10000), 0)
	write(t, filepath.Join(old, "sub", "b.bin"), strings.Repeat("b", 10000), 0)
	info := treeInfo(context.Background(), old, 4096)

	// Algo ha cambiado dentro después del «análisis»: no se toca.
	stale := PlanItem{Category: CatIdle, Action: ActDelete, Item: Item{Path: old, Personal: true,
		Op: Op{Kind: OpDir, Path: old, ModTime: info.Latest.Add(-time.Hour)}}}
	res := cleanWith(context.Background(), planFor(tmp, stale), CleanOptions{}, env)
	if len(res.Skipped) != 1 || !exists(filepath.Join(old, "a.bin")) {
		t.Fatalf("debería saltarse: %+v", res)
	}
	// Simulación: no toca nada.
	ok := stale
	ok.Item.Op.ModTime = info.Latest
	res = cleanWith(context.Background(), planFor(tmp, ok), CleanOptions{Dry: true}, env)
	if res.Counted != info.Bytes || !exists(filepath.Join(old, "a.bin")) {
		t.Fatalf("simulación: %+v", res)
	}
	// De verdad (borrado definitivo, sin Papelera).
	res = cleanWith(context.Background(), planFor(tmp, ok), CleanOptions{}, env)
	if len(res.Errors) > 0 || len(res.Skipped) > 0 || exists(old) {
		t.Fatalf("debería borrarse: %+v", res)
	}
	if res.Files != 2 || res.Counted != info.Bytes {
		t.Errorf("recuento: %+v (esperaba %d)", res, info.Bytes)
	}
}

func TestCleanRefusesOutsideRules(t *testing.T) {
	tmp := t.TempDir()
	env, prof := fakeEnv(t, tmp)
	appdata := filepath.Join(prof, "AppData", "Roaming", "App")
	write(t, filepath.Join(appdata, "datos.db"), "x", 0)
	docs := filepath.Join(prof, "Documents")
	write(t, filepath.Join(docs, "carta.txt"), "x", 0)
	items := []PlanItem{
		{Action: ActDelete, Item: Item{Op: Op{Kind: OpDir, Path: appdata}}},
		{Action: ActDelete, Item: Item{Op: Op{Kind: OpDir, Path: docs}}},
		{Action: ActDelete, Item: Item{Op: Op{Kind: OpDir, Path: prof}}},
		{Action: ActDelete, Item: Item{Op: Op{Kind: OpContents, Path: docs}}},
		{Action: ActDelete, Item: Item{Op: Op{Kind: OpFile, Path: filepath.Join(appdata, "datos.db"), Size: 1}}},
	}
	res := cleanWith(context.Background(), planFor(tmp, items...), CleanOptions{}, env)
	if len(res.Skipped) != len(items) {
		t.Errorf("todo debería rechazarse: %+v", res)
	}
	if !exists(filepath.Join(appdata, "datos.db")) || !exists(filepath.Join(docs, "carta.txt")) {
		t.Fatal("¡se ha borrado algo que no se debía!")
	}
}

func TestCleanDuplicate(t *testing.T) {
	tmp := t.TempDir()
	env, prof := fakeEnv(t, tmp)
	keep := filepath.Join(prof, "Pictures", "foto.jpg")
	dup := filepath.Join(prof, "Downloads", "foto.jpg")
	data := strings.Repeat("foto", 5000)
	write(t, keep, data, 0)
	write(t, dup, data, 0)
	h, err := HashFile(context.Background(), dup)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(dup)
	it := func() PlanItem {
		return PlanItem{Category: CatDuplicates, Action: ActDelete, Item: Item{Path: dup, Personal: true,
			Op: Op{Kind: OpFile, Path: dup, Size: fi.Size(), ModTime: fi.ModTime(), Keep: keep, Hash: h}}}
	}
	// Si la copia que se conserva cambia (mismo tamaño, otro contenido), no se borra.
	write(t, keep, strings.Repeat("otra", 5000), 0)
	res := cleanWith(context.Background(), planFor(tmp, it()), CleanOptions{}, env)
	if len(res.Skipped) != 1 || !exists(dup) {
		t.Fatalf("debería saltarse: %+v", res)
	}
	write(t, keep, data, 0)
	res = cleanWith(context.Background(), planFor(tmp, it()), CleanOptions{}, env)
	if len(res.Skipped) > 0 || len(res.Errors) > 0 || exists(dup) || !exists(keep) {
		t.Fatalf("debería borrar solo la copia: %+v", res)
	}
}

func TestCopyVerified(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "a.bin")
	write(t, src, strings.Repeat("z", 3<<20), 48*time.Hour)
	fi, _ := os.Stat(src)
	dst := filepath.Join(tmp, "b.bin")
	if err := copyVerified(context.Background(), src, dst, fi); err != nil {
		t.Fatal(err)
	}
	a, _ := HashFile(context.Background(), src)
	b, _ := HashFile(context.Background(), dst)
	dfi, _ := os.Stat(dst)
	if a != b || !dfi.ModTime().Equal(fi.ModTime()) || exists(dst+".appguard-tmp") {
		t.Error("la copia no es idéntica o no conserva la fecha")
	}
	if err := copyVerified(context.Background(), src, dst, fi); err == nil {
		t.Error("no debe sobrescribir")
	}
}

// Mover una carpeta: lo que aparece o cambia mientras se copia no se borra
// del original (no está en la copia).
func TestMoveTreeKeepsWhatChangesDuringCopy(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "C", "Viejo")
	dst := filepath.Join(tmp, "D", "Movido desde C", "Viejo")
	write(t, filepath.Join(src, "a.bin"), strings.Repeat("a", 9000), 48*time.Hour)
	write(t, filepath.Join(src, "sub", "b.bin"), strings.Repeat("b", 9000), 48*time.Hour)
	write(t, filepath.Join(src, "sub", "c.bin"), strings.Repeat("c", 9000), 48*time.Hour)
	if err := os.MkdirAll(filepath.Join(src, "vacía"), 0o755); err != nil {
		t.Fatal(err)
	}
	files, dirs, links := listTree(src)
	if links || len(files) != 3 || len(dirs) != 2 {
		t.Fatalf("listado: %d archivos, %d carpetas, enlaces=%v", len(files), len(dirs), links)
	}
	afterCopy = func() {
		write(t, filepath.Join(src, "sub", "nuevo.txt"), "apareció durante la copia", 0)
		write(t, filepath.Join(src, "a.bin"), strings.Repeat("A", 9001), 0)
	}
	defer func() { afterCopy = nil }()
	err := moveTree(context.Background(), src, dst, files, dirs)
	if err == nil {
		t.Fatal("debería avisar de que quedan archivos en el original")
	}
	for _, p := range []string{filepath.Join(src, "sub", "nuevo.txt"), filepath.Join(src, "a.bin")} {
		if !exists(p) {
			t.Fatalf("¡se ha borrado %s, que no estaba en la copia!", p)
		}
	}
	if exists(filepath.Join(src, "sub", "b.bin")) || exists(filepath.Join(src, "vacía")) {
		t.Error("lo copiado y sin cambios debería haberse quitado del original")
	}
	for _, p := range []string{filepath.Join(dst, "a.bin"), filepath.Join(dst, "sub", "b.bin"), filepath.Join(dst, "sub", "c.bin"), filepath.Join(dst, "vacía")} {
		if !exists(p) {
			t.Errorf("falta en la copia: %s", p)
		}
	}

	// Sin cambios: se mueve entera.
	src2 := filepath.Join(tmp, "C", "Otro")
	dst2 := filepath.Join(tmp, "D", "Movido desde C", "Otro")
	write(t, filepath.Join(src2, "x", "y.bin"), strings.Repeat("y", 5000), 48*time.Hour)
	files, dirs, _ = listTree(src2)
	if err := moveTree(context.Background(), src2, dst2, files, dirs); err != nil {
		t.Fatal(err)
	}
	if exists(src2) || !exists(filepath.Join(dst2, "x", "y.bin")) {
		t.Error("debería haberse movido entera")
	}
}

func TestListTreeSeesLinks(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "carpeta")
	write(t, filepath.Join(dir, "a.txt"), "x", 0)
	junction(t, filepath.Join(dir, "enlace"), tmp)
	if _, _, links := listTree(dir); !links {
		t.Error("debería ver la unión")
	}
}

func TestReserveBin(t *testing.T) {
	c := &cleaner{binCap: 100, binKnown: true, binLeft: 50}
	if c.reserveBin(30) != nil || c.reserveBin(30) == nil || c.reserveBin(20) != nil || c.reserveBin(1) == nil {
		t.Errorf("la Papelera debe ir llenándose: quedan %d", c.binLeft)
	}
	c = &cleaner{binCap: 0, binKnown: true, binLeft: 1 << 40}
	if c.reserveBin(1) == nil {
		t.Error("sin Papelera (borrado directo configurado) no se envía nada")
	}
}

// Comprimir una carpeta con una unión dentro se salta (compact /s podría
// seguirla); se prueba en simulación, sin llegar a ejecutar compact.
func TestCompressRefusesLinks(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "logs")
	write(t, filepath.Join(dir, "a.log"), strings.Repeat("l", 5000), 0)
	c := &cleaner{ctx: context.Background(), dry: true, vol: Volume{FS: "NTFS", Cluster: 4096}}
	// Al simular cuenta lo estimado (antes salía 0 B).
	if n, err := c.compress(dir, true, 8192, 3000); err != nil || n != 3000 {
		t.Fatalf("sin enlaces debería poder comprimirse (estimado 3000): %d %v", n, err)
	}
	junction(t, filepath.Join(dir, "enlace"), tmp)
	_, err := c.compress(dir, true, 8192, 3000)
	var sk skipErr
	if !errors.As(err, &sk) {
		t.Fatalf("con una unión dentro debería saltarse: %v", err)
	}
}

// Si una parte de la Papelera no se puede vaciar, se informa (antes se
// daba por hecha). En simulación: no se borra nada.
func TestEmptyBinReportsFailures(t *testing.T) {
	tmp := t.TempDir()
	sid := filepath.Join(tmp, "$Recycle.Bin", "S-1-5-21-1-2-3-1001")
	write(t, filepath.Join(sid, "$Rabc.txt"), "x", 0)
	c := &cleaner{ctx: context.Background(), dry: true, vol: Volume{Root: tmp + `\`, Cluster: 4096}}
	if _, err := c.emptyBin(); err != nil {
		t.Fatalf("legible: %v", err)
	}
	if out, err := exec.Command("icacls", sid, "/deny", "*S-1-1-0:(RD)").CombinedOutput(); err != nil {
		t.Skipf("icacls: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("icacls", sid, "/remove:d", "*S-1-1-0").Run() })
	if _, err := os.ReadDir(sid); err == nil {
		t.Skip("se sigue pudiendo leer (¿privilegio de copia de seguridad?)")
	}
	// Sin permisos de administrador es lo esperado (el análisis tampoco la
	// cuenta); con ellos, es un fallo y se dice.
	if _, err := c.emptyBin(); err != nil {
		t.Errorf("sin permisos no es un fallo: %v", err)
	}
	c.elevated = true
	if _, err := c.emptyBin(); err == nil {
		t.Error("debería avisar de que no se ha podido vaciar")
	}
}

// Al cancelar, lo que ya se está borrando termina (no se queda a medias).
func TestCancelDoesNotCutDeletion(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "cache")
	for i := 0; i < 50; i++ {
		write(t, filepath.Join(dir, "sub", strings.Repeat("x", i%7+1)+string(rune('a'+i%26))+".bin"), "datos", 0)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &cleaner{ctx: ctx, hold: context.WithoutCancel(ctx), vol: Volume{Cluster: 4096}, now: time.Now()}
	if _, err := c.location(Op{Kind: OpContents, Path: dir}); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("el borrado se ha quedado a medias: quedan %d", len(ents))
	}
}
