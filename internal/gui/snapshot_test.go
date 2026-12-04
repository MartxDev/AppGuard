package gui

import (
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"appguard/internal/core"
	"appguard/internal/space"
)

// fakeSetup simula una instalación ya existente (para el asistente de
// actualización) sin tocar el sistema.
type fakeSetup struct{ installed bool }

func (f fakeSetup) Info() SetupInfo {
	return SetupInfo{Installed: f.installed, Version: "0.9.0", Dir: `C:\Program Files\AppGuard`}
}
func (fakeSetup) Install(o SetupOptions, out io.Writer) error {
	io.WriteString(out, "Copiando AppGuard…\n✓ servicio registrado\n")
	return nil
}
func (fakeSetup) Uninstall(bool, io.Writer) error { return nil }
func (fakeSetup) SetTrayAtLogon(bool) error       { return nil }
func (fakeSetup) LaunchInstalled() error          { return nil }
func (fakeSetup) TestNotification() error         { return nil }

type renderer struct {
	t   *testing.T
	a   *App
	win *headless.Window
	sz  image.Point
	dir string
}

// frame dibuja un fotograma; repite unas cuantas veces para que el trabajo
// en segundo plano (a.async) termine y se aplique.
func (r *renderer) frame(settle time.Duration) {
	r.t.Helper()
	deadline := time.Now().Add(settle)
	for {
		r.a.drain()
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(r.sz)}
		func() {
			defer func() {
				if e := recover(); e != nil {
					r.t.Fatalf("pánico al maquetar: %v", e)
				}
			}()
			r.a.frame(gtx)
		}()
		if err := r.win.Frame(&ops); err != nil {
			r.t.Fatal(err)
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func (r *renderer) shot(name string, settle time.Duration) {
	r.t.Helper()
	r.frame(settle)
	if r.dir == "" {
		return
	}
	img := image.NewRGBA(image.Rectangle{Max: r.sz})
	if err := r.win.Screenshot(img); err != nil {
		r.t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(r.dir, name+".png"))
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		r.t.Fatal(err)
	}
}

// TestRenderScreens maqueta y dibuja cada pantalla con el backend de
// demostración. Con APPGUARD_SNAPSHOTS=<carpeta> guarda las capturas.
func TestRenderScreens(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("TMP", t.TempDir())
	t.Setenv("TEMP", os.Getenv("TMP"))
	sz := image.Pt(1240, 800)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("sin GPU para renderizar: %v", err)
	}
	defer win.Release()
	b := core.NewDemo()
	r := &renderer{t: t, win: win, sz: sz, dir: os.Getenv("APPGUARD_SNAPSHOTS")}
	r.a = newApp(Options{Backend: b, Version: "1.0.0"}, nil)

	r.shot("01-inicio", 600*time.Millisecond)
	r.a.goPage("targets")
	r.shot("02-vigiladas", 500*time.Millisecond)

	// Desinstalación limpia: revisión y ejecución.
	ps, _ := b.InstalledPrograms()
	var cool, shady core.Proposal
	for _, p := range ps {
		switch {
		case strings.HasPrefix(p.DisplayName, "CoolPDF"):
			cool, _ = b.FromProgram(p)
		case strings.HasPrefix(p.DisplayName, "Shady"):
			shady, _ = b.FromProgram(p)
		}
	}
	if cool.Target.DisplayName == "" || shady.Target.DisplayName == "" {
		t.Fatal("la demo no tiene los programas esperados")
	}
	r.a.goPage("uninstall")
	r.shot("03-desinstalar", 600*time.Millisecond)
	rv := newReview(r.a, cool.Target, cool.Warnings, reviewUninstall)
	r.a.push(rv)
	r.shot("04-revisar-desinstalacion", 400*time.Millisecond)
	if got := rv.target(); got.Action.Watches() || got.BlockIFEO {
		t.Fatalf("la desinstalación limpia no debe quedar vigilada: %+v", got)
	}
	run := newRun(r.a, rv.target(), runUninstall, false)
	r.a.push(run)
	r.shot("05-desinstalando", 3*time.Second)
	if !run.done {
		t.Fatal("la desinstalación de la demo no terminó")
	}
	// Al salir del resultado, "Desinstalar limpio" empieza de nuevo y el
	// programa ya no aparece en la lista.
	r.a.goRoot("home")
	r.a.goPage("uninstall")
	src0, ok := r.a.section().top().(*sourceView)
	if !ok {
		t.Fatalf("tras desinstalar, la sección debía volver a la lista y muestra %T", r.a.section().top())
	}
	src0.progs.bySize = true
	r.shot("05b-lista-por-tamano", 2500*time.Millisecond)
	if len(src0.progs.items) == 0 {
		t.Fatal("la lista de programas no se cargó")
	}
	for _, it := range src0.progs.items {
		if strings.HasPrefix(it.title, "CoolPDF") {
			t.Fatal("el programa desinstalado sigue apareciendo en la lista")
		}
		if it.prog != nil && it.size == 0 {
			t.Errorf("%s no tiene tamaño", it.title)
		}
	}
	vis := src0.progs.visible()
	for i := 1; i < len(vis); i++ {
		if vis[i].size > vis[i-1].size {
			t.Fatalf("orden por tamaño incorrecto: %s antes que %s", vis[i-1].title, vis[i].title)
		}
	}
	// Un segundo clic en la sección también reinicia un flujo terminado.
	run2 := newRun(r.a, rv.target(), runUninstall, false)
	r.a.push(run2)
	r.frame(3 * time.Second)
	r.a.navClick(r.a.sectionIndex("uninstall"))
	if _, ok := r.a.section().top().(*sourceView); !ok {
		t.Fatalf("el clic en la sección debía volver a la lista y muestra %T", r.a.section().top())
	}

	// Bloqueo: revisión con opciones y procesos.
	r.a.goRoot("block")
	r.a.push(newReview(r.a, shady.Target, shady.Warnings, reviewBlock))
	r.shot("06-revisar-bloqueo", 400*time.Millisecond)
	r.a.goRoot("block")
	src := r.a.section().top().(*sourceView)
	src.tab = 1
	src.procs.load()
	r.frame(500 * time.Millisecond)
	for _, it := range src.procs.items {
		if strings.HasPrefix(it.g.Name, "fk_") {
			it.check.Value = true
		}
	}
	r.shot("07-procesos", 200*time.Millisecond)
	src.tab = 2
	src.rule.exe.SetText("fk_*.exe")
	src.rule.dirtyAt = time.Now().Add(-time.Second)
	r.shot("08-patron", 600*time.Millisecond)
	if len(src.rule.preview) == 0 {
		t.Fatal("la vista previa del patrón no encontró los procesos de la demo")
	}
	src.tab = 3
	r.shot("08b-catalogo", 600*time.Millisecond)
	if src.cat.loading || len(src.cat.visible()) == 0 {
		t.Fatal("el catálogo no se cargó")
	}

	// Liberar espacio: elegir disco, análisis, resultados, decidir uno a
	// uno, simular y liberar.
	r.a.goPage("space")
	r.shot("08c-espacio", 500*time.Millisecond)
	sh, ok := r.a.section().top().(*spaceHomeView)
	if !ok || len(sh.vols) == 0 || sh.sel != `C:\` {
		t.Fatalf("la pantalla de discos no se cargó bien: %T", r.a.section().top())
	}
	sh.mode = space.Full
	vol, _ := sh.volume()
	sc := newSpaceScan(r.a, vol, space.Full)
	r.a.push(sc)
	r.shot("08d-espacio-analizando", 900*time.Millisecond)
	r.frame(3 * time.Second)
	res, ok := r.a.section().top().(*spaceResultsView)
	if !ok {
		t.Fatalf("tras analizar debía mostrar los resultados y muestra %T", r.a.section().top())
	}
	if len(r.a.section().stack) != 2 {
		t.Fatalf("el análisis terminado debía sustituirse por los resultados (pila de %d)", len(r.a.section().stack))
	}
	est := res.s.rep.Estimate(res.s.sel)
	if est.Now <= 0 {
		t.Fatal("la demo debía estimar algo que liberar")
	}
	res.expanded[space.CatBrowsers] = true
	r.shot("08e-espacio-resultados", 300*time.Millisecond)
	res.tier = 3
	r.shot("08f-espacio-tu-decides", 300*time.Millisecond)
	res.tier = 0
	iv := newSpaceItems(r.a, res.s, space.CatLarge)
	r.a.push(iv)
	r.shot("08g-espacio-grandes", 300*time.Millisecond)
	// Aplicar las sugerencias marca solo lo sugerido (nunca desinstalar).
	for _, it := range res.s.rep.Category(space.CatLarge).Items {
		if it.Suggest != "" && it.Suggest != space.ActKeep && it.Suggest != space.ActUninstall {
			res.s.sel.Items[it.ID] = it.Suggest
		}
	}
	r.a.pop()
	plan := res.s.rep.BuildPlan(res.s.sel)
	for _, pi := range plan.Items {
		if pi.Item.Personal && pi.Action == space.ActDelete && !pi.Recycle && !pi.Item.TooBigForBin {
			t.Fatalf("con la Papelera elegida, %s no debía borrarse definitivamente", pi.Item.Path)
		}
	}
	dry := newSpaceRun(r.a, res.s, plan, true)
	r.a.push(dry)
	r.frame(6 * time.Second)
	if !dry.done {
		t.Fatal("la simulación de la demo no terminó")
	}
	r.shot("08h-espacio-simulacion", 100*time.Millisecond)
	r.a.pop()
	srun := newSpaceRun(r.a, res.s, plan, false)
	r.a.push(srun)
	r.frame(6 * time.Second)
	if !srun.done || srun.res.Freed <= 0 {
		t.Fatalf("la limpieza de la demo no terminó o no liberó nada (%v, %d)", srun.done, srun.res.Freed)
	}
	r.shot("08i-espacio-liberado", 100*time.Millisecond)
	if r.a.spaceLast[`C:\`] != nil {
		t.Fatal("tras liberar, el análisis anterior no debe ofrecerse")
	}
	r.a.navClick(r.a.sectionIndex("space"))
	if _, ok := r.a.section().top().(*spaceHomeView); !ok {
		t.Fatalf("el clic en la sección debía volver a elegir disco y muestra %T", r.a.section().top())
	}

	r.a.goPage("activity")
	r.shot("09-actividad", 500*time.Millisecond)
	if av, ok := r.a.section().top().(*activityView); ok {
		av.tab = 3
		r.shot("09b-informes", 200*time.Millisecond)
		if len(av.reports) == 0 {
			t.Fatal("la demo debía tener informes (al menos el de la desinstalación de antes)")
		}
		av.tab = 4
		r.shot("09c-copias-registro", 200*time.Millisecond)
		if len(av.backups) == 0 {
			t.Fatal("la demo debía tener una copia del registro")
		}
		av.tab = 0
	}
	r.a.goPage("settings")
	r.shot("10-ajustes", 500*time.Millisecond)
	if sv, ok := r.a.section().top().(*settingsView); ok {
		sv.list.Position.First, sv.list.Position.Offset = 7, 0
		r.shot("10-ajustes-seguridad", 300*time.Millisecond)
		sv.list.Position.First, sv.list.Position.Offset = 10, 0
		r.shot("10a-ajustes-actualizaciones", 300*time.Millisecond)
		sv.list.Position.First = 0
	}
	// Actualización (simulada): aviso, descarga verificada e instalación.
	if !r.a.updateAvailable() {
		t.Fatal("la demo debía ofrecer una versión nueva")
	}
	uv := newUpdateView(r.a)
	r.a.push(uv)
	r.shot("10b-actualizando", 700*time.Millisecond)
	r.shot("10c-actualizado", 3*time.Second)
	if uv.stage != updDone || len(uv.lines) == 0 {
		t.Fatalf("la actualización de la demo no terminó (etapa %d, %d líneas, %s)", uv.stage, len(uv.lines), uv.err)
	}
	if r.a.updateAvailable() {
		t.Fatal("tras actualizar no debe seguir ofreciéndose la versión")
	}
	r.a.goRoot("settings")
	if _, ok := r.a.section().top().(*settingsView); !ok {
		t.Fatalf("tras actualizar, Ajustes debía volver a su raíz y muestra %T", r.a.section().top())
	}

	// Capas: paleta de comandos y diálogo.
	r.a.goPage("home")
	r.a.pal.open = true
	r.a.pal.cmds = r.a.commands()
	r.a.pal.filter()
	r.shot("11-paleta", 200*time.Millisecond)
	r.a.pal.close()
	r.a.askSelfUninstall()
	r.shot("12-dialogo", 200*time.Millisecond)
	r.a.dialog = nil

	// Asistente de actualización.
	r.a.opts.Setup = fakeSetup{installed: true}
	r.a.setup = r.a.opts.Setup.Info()
	r.a.wizard, r.a.installing = newSetupWizard(r.a), true
	r.shot("13-asistente", 200*time.Millisecond)
	r.a.wizard.install()
	r.shot("14-asistente-hecho", 500*time.Millisecond)
	if r.a.wizard.stage != wizDone {
		t.Fatalf("el asistente no terminó: %v %s", r.a.wizard.stage, r.a.wizard.err)
	}
}
