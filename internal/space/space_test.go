package space

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"appguard/internal/safety"
)

func testEnv() Env {
	r := safety.DefaultRoots()
	r.Profiles = []string{`C:\Users\ana`, `C:\Users\pablo`}
	return Env{Roots: r, Profiles: []Profile{{Dir: `C:\Users\ana`, Name: "ana"}, {Dir: `C:\Users\pablo`, Name: "pablo"}},
		LocalAppData: `C:\Users\ana\AppData\Local`}
}

var volC = Volume{Root: `C:\`}

func TestCheckOpContents(t *testing.T) {
	env := testEnv()
	ok := []Op{
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Temp`, MinAge: day},
		{Kind: OpContents, Path: `C:\Users\pablo\AppData\Local\Temp`, MinAge: 2 * day},
		{Kind: OpContents, Path: `C:\Windows\Temp`, MinAge: day},
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Google\Chrome\User Data\Default\Cache`},
		{Kind: OpContents, Path: `c:\users\ana\appdata\local\google\chrome\user data\profile 2\code cache`},
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Mozilla\Firefox\Profiles\x1y2.default-release\cache2`},
		{Kind: OpFiles, Path: `C:\Users\ana\AppData\Local\Microsoft\Windows\Explorer`, Pattern: "thumbcache_*.db"},
		{Kind: OpFiles, Path: `C:\Windows`, Pattern: "MEMORY.DMP", MinAge: 3 * day},
		{Kind: OpContents, Path: `C:\Windows\SoftwareDistribution\Download`, MinAge: 10 * day},
		{Kind: OpRecycleBin, Path: `C:\`},
	}
	for _, op := range ok {
		if err := CheckOp(op, env, volC); err != nil {
			t.Errorf("debería permitirse %+v: %v", op, err)
		}
	}
	bad := []Op{
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Temp`},                            // sin la antigüedad mínima
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local`, MinAge: day},                    // no es una ubicación
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Temp\..\..`, MinAge: day},         // con ..
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Google\Chrome\User Data`},         // perfil entero
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Google\Chrome\User Data\*\Cache`}, // comodín literal
		{Kind: OpContents, Path: `C:\Users\ana\AppData\Local\Google\Chrome\User Data\Default\Cookies`},
		{Kind: OpContents, Path: `C:\Users\otro\AppData\Local\Temp`, MinAge: day}, // perfil desconocido
		{Kind: OpFiles, Path: `C:\Users\ana\AppData\Local\Microsoft\Windows\Explorer`, Pattern: "*"},
		{Kind: OpFiles, Path: `C:\Windows`, Pattern: "*.dmp", MinAge: 3 * day},
		{Kind: OpContents, Path: `D:\Users\ana\AppData\Local\Temp`, MinAge: day},
		{Kind: OpRecycleBin, Path: `C:\Users`},
		{Kind: OpRecycleBin, Path: `D:\`},
		{Kind: "otra", Path: `C:\x\y`},
	}
	for _, op := range bad {
		if err := CheckOp(op, env, volC); err == nil {
			t.Errorf("debería rechazarse %+v", op)
		}
	}
}

func TestCheckOpPersonal(t *testing.T) {
	env := testEnv()
	ok := []Op{
		{Kind: OpFile, Path: `C:\Users\ana\Downloads\Win11.iso`, Size: 5 << 30},
		{Kind: OpFile, Path: `C:\Datos\videos\boda.mkv`, Size: 1},
		{Kind: OpDir, Path: `C:\Users\ana\Proyectos\web\node_modules`, Regen: true},
		{Kind: OpDir, Path: `C:\Users\ana\Videos\Proyectos-2022`},
		{Kind: OpDir, Path: `C:\Windows.old`},
		{Kind: OpFile, Path: `C:\Users\ana\Pictures\a (1).jpg`, Size: 10, Keep: `C:\Users\ana\Pictures\a.jpg`, Hash: strings.Repeat("ab", 32)},
	}
	for _, op := range ok {
		if err := CheckOp(op, env, volC); err != nil {
			t.Errorf("debería permitirse %+v: %v", op, err)
		}
	}
	bad := []Op{
		{Kind: OpFile, Path: `C:\Windows\System32\ntoskrnl.exe`, Size: 1},
		{Kind: OpFile, Path: `C:\pagefile.sys`, Size: 1},
		{Kind: OpFile, Path: `C:\Users\ana\pagefile.sys`, Size: 1},
		{Kind: OpFile, Path: `C:\Program Files\Juego\data.pak`, Size: 1},
		{Kind: OpFile, Path: `C:\ProgramData\x\y.bin`, Size: 1},
		{Kind: OpFile, Path: `C:\Users\ana\AppData\Roaming\App\data.db`, Size: 1},
		{Kind: OpFile, Path: `C:\Users\ana\Downloads\x.iso`},               // sin tamaño
		{Kind: OpFile, Path: `D:\Datos\x.iso`, Size: 1},                    // otro disco
		{Kind: OpFile, Path: `C:\x.iso`, Size: 1},                          // demasiado corta
		{Kind: OpDir, Path: `C:\Users\ana\Documents`},                      // carpeta del perfil
		{Kind: OpDir, Path: `C:\Users\ana`},                                // perfil
		{Kind: OpDir, Path: `C:\Users\ana\Proyectos\web\src`, Regen: true}, // no se regenera
		{Kind: OpDir, Path: `C:\Program Files\App`},                        // programa
		{Kind: OpDir, Path: `D:\Windows.old`},                              // no es el de Windows
		{Kind: OpFile, Path: `C:\Users\ana\Pictures\a.jpg`, Size: 1, Keep: `C:\Users\ana\Pictures\a.jpg`, Hash: strings.Repeat("ab", 32)},
		{Kind: OpFile, Path: `C:\Users\ana\Pictures\b.jpg`, Size: 1, Keep: `C:\Users\ana\Pictures\a.jpg`, Hash: "xyz"},
	}
	for _, op := range bad {
		if err := CheckOp(op, env, volC); err == nil {
			t.Errorf("debería rechazarse %+v", op)
		}
	}
}

func TestCheckOpCommands(t *testing.T) {
	env := testEnv()
	good := []Op{
		{Kind: OpCommand, Command: CmdDockerBuildCache},
		{Kind: OpCommand, Command: CmdDockerVolume, Arg: "pg-data_tienda.1"},
		{Kind: OpCommand, Command: CmdDockerCompact, Arg: `C:\Users\ana\AppData\Local\Docker\wsl\disk\docker_data.vhdx`},
		{Kind: OpCommand, Command: CmdDockerCompact, Arg: `C:\Users\ana\AppData\Local\Docker\wsl\data\ext4.vhdx`},
		{Kind: OpCommand, Command: CmdHibernateOff},
	}
	for _, op := range good {
		if err := CheckOp(op, env, volC); err != nil {
			t.Errorf("debería permitirse %+v: %v", op, err)
		}
	}
	bad := []Op{
		{Kind: OpCommand, Command: "rm -rf"},
		{Kind: OpCommand, Command: CmdDockerVolume, Arg: "x; docker rm -f"},
		{Kind: OpCommand, Command: CmdDockerVolume, Arg: "-f"},
		{Kind: OpCommand, Command: CmdDockerCompact, Arg: `C:\Users\ana\Ubuntu\ext4.vhdx`},
		{Kind: OpCommand, Command: CmdDockerCompact, Arg: `C:\Users\ana\AppData\Local\Docker\wsl\disk\..\..\x.vhdx`},
	}
	for _, op := range bad {
		if err := CheckOp(op, env, volC); err == nil {
			t.Errorf("debería rechazarse %+v", op)
		}
	}
	if err := CheckOp(Op{Kind: OpCommand, Command: CmdHibernateOff}, env, Volume{Root: `D:\`}); err == nil {
		t.Error("la hibernación solo se desactiva desde el disco de Windows")
	}
}

func TestEveryLocationValidates(t *testing.T) {
	env := testEnv()
	for _, l := range Locations() {
		for _, p := range l.Expand(env) {
			p = strings.ReplaceAll(p, "*", "Default")
			op := Op{Kind: l.Kind, Path: p, Pattern: l.Pattern, MinAge: l.MinAge}
			if err := CheckOp(op, env, volC); err != nil {
				t.Errorf("%s (%s): %v", l.Label, p, err)
			}
		}
		if l.Kind != OpContents && l.Kind != OpFiles {
			t.Errorf("%s: tipo %q", l.Label, l.Kind)
		}
	}
}

func TestSuggestFile(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := now.AddDate(-1, 0, 0)
	cases := []struct {
		f    FileFacts
		want Action
	}{
		{FileFacts{Path: `C:\Users\ana\Downloads\Win11.iso`, LastUsed: old, CanMove: true}, ActDelete},
		{FileFacts{Path: `C:\Users\ana\Downloads\fotos.zip`, LastUsed: old, Extracted: `C:\Users\ana\Downloads\fotos`}, ActDelete},
		{FileFacts{Path: `C:\Users\ana\Videos\boda.mkv`, LastUsed: old, CanMove: true}, ActMove},
		{FileFacts{Path: `C:\Users\ana\Videos\boda.mkv`, LastUsed: old}, ActKeep},
		{FileFacts{Path: `C:\Users\ana\Videos\boda.mkv`, LastUsed: now.AddDate(0, 0, -3), CanMove: true}, ActKeep},
		{FileFacts{Path: `C:\Users\ana\Docs\ventas.csv`, LastUsed: old, CanCompress: true, Ratio: 0.7}, ActCompress},
		{FileFacts{Path: `C:\Users\ana\Docs\ventas.csv`, LastUsed: old, CanCompress: true, Ratio: 0.1}, ActKeep},
		{FileFacts{Path: `C:\VMs\ubuntu.vhdx`, LastUsed: old, CanMove: true}, ActKeep},
	}
	for _, c := range cases {
		got, why, acts := SuggestFile(c.f, now)
		if got != c.want {
			t.Errorf("%s: %s (%s), quería %s", c.f.Path, got, why, c.want)
		}
		if got != ActKeep {
			found := false
			for _, a := range acts {
				found = found || a == got
			}
			if !found {
				t.Errorf("%s: la sugerencia %s no está entre las acciones %v", c.f.Path, got, acts)
			}
		}
	}
	if _, _, acts := SuggestFile(FileFacts{Path: `C:\VMs\a.vmdk`}, now); len(acts) != 0 {
		t.Errorf("un disco de máquina virtual no debe ofrecer acciones: %v", acts)
	}
	if _, _, acts := SuggestFile(FileFacts{Path: `C:\x\peli.mp4`, CanCompress: true}, now); contains(acts, ActCompress) {
		t.Error("no se ofrece comprimir vídeo")
	}
}

func TestSuggestFolder(t *testing.T) {
	if a, _, acts := SuggestFolder(FolderFacts{Program: "Juego"}); a != ActUninstall || len(acts) != 1 {
		t.Errorf("programa: %s %v", a, acts)
	}
	if a, _, _ := SuggestFolder(FolderFacts{Size: 10, MediaBytes: 8, CanMove: true}); a != ActMove {
		t.Errorf("multimedia: %s", a)
	}
	if a, _, _ := SuggestFolder(FolderFacts{Size: 10, ZipBytes: 8, CanCompress: true}); a != ActCompress {
		t.Errorf("documentos: %s", a)
	}
	if a, _, _ := SuggestFolder(FolderFacts{Size: 10}); a != ActKeep {
		t.Errorf("sin datos: %s", a)
	}
}

func TestChooseKeeper(t *testing.T) {
	t0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	paths := []string{`C:\Users\ana\Downloads\foto.jpg`, `C:\Users\ana\Pictures\foto.jpg`, `C:\Users\ana\Pictures\foto (1).jpg`}
	if k := ChooseKeeper(paths, []time.Time{t0, t0.Add(time.Hour), t0}); k != 1 {
		t.Errorf("conserva %d", k)
	}
	paths = []string{`C:\a\x.bin`, `C:\b\x.bin`}
	if k := ChooseKeeper(paths, []time.Time{t0.Add(time.Hour), t0}); k != 1 {
		t.Errorf("debería conservar la más antigua: %d", k)
	}
}

func TestIsLowAndMonths(t *testing.T) {
	const gb = 1 << 30
	cases := []struct {
		total, free int64
		want        bool
	}{{476 * gb, 40 * gb, false}, {476 * gb, 20 * gb, true}, {476 * gb, 4 * gb, true}, {1800 * gb, 100 * gb, false}, {64 * gb, 6 * gb, true}, {64 * gb, 8 * gb, false}, {0, 0, false}}
	for _, c := range cases {
		if IsLow(c.total, c.free) != c.want {
			t.Errorf("IsLow(%d GB, %d GB) != %v", c.total/gb, c.free/gb, c.want)
		}
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if MonthsAgo(now.AddDate(0, 0, -10), now) != 0 || MonthsAgo(now.AddDate(0, 0, -65), now) != 2 || MonthsAgo(now.AddDate(-2, 0, 0), now) != -1 {
		t.Error("MonthsAgo")
	}
}

func TestDockerParse(t *testing.T) {
	for s, want := range map[string]int64{"8.087GB (64%)": 8087000000, "498.7MB (99%)": 498700000, "0B": 0, "20.58GB": 20580000000, "1.5kB": 1500} {
		got, err := ParseDockerSize(s)
		if err != nil || got != want {
			t.Errorf("%q = %d, %v", s, got, err)
		}
	}
	if _, err := ParseDockerSize("N/A"); err == nil {
		t.Error("N/A no es un tamaño")
	}
	out := `{"Active":"14","Reclaimable":"8.087GB (64%)","Size":"12.49GB","TotalCount":"44","Type":"Images"}
{"Active":"11","Reclaimable":"498.7MB (99%)","Size":"500MB","TotalCount":"17","Type":"Containers"}
{"Active":"10","Reclaimable":"5.489GB (72%)","Size":"7.572GB","TotalCount":"74","Type":"Local Volumes"}
{"Active":"0","Reclaimable":"20.58GB","Size":"20.58GB","TotalCount":"104","Type":"Build Cache"}`
	df, err := ParseDockerDF(out)
	if err != nil {
		t.Fatal(err)
	}
	if df.Images.Reclaimable != 8087000000 || df.Containers.Total != 17 || df.BuildCache.Reclaimable != 20580000000 || df.Volumes.Active != 10 {
		t.Errorf("%+v", df)
	}
	det := `{"Images":[{"Containers":"0","ID":"sha256:a3","Repository":"\u003cnone\u003e","Tag":"\u003cnone\u003e","UniqueSize":"29.84MB","Size":"573MB"},{"Containers":"1","ID":"sha256:5c","Repository":"api","Tag":"latest","UniqueSize":"N/A","Size":"146MB"}],
"Volumes":[{"Name":"40855c","Links":"0","Size":"49.34MB","Labels":"com.docker.volume.anonymous="},{"Name":"pg","Links":"1","Size":"213.8MB","Labels":""}],"Containers":[],"BuildCache":[]}`
	d, err := ParseDockerDetail(det)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Images) != 2 || !d.Images[0].Dangling() || d.Images[0].Unique != 29840000 || d.Images[1].Unique != 146000000 {
		t.Errorf("imágenes: %+v", d.Images)
	}
	if len(d.Volumes) != 2 || !d.Volumes[0].Anonymous || d.Volumes[1].Links != 1 || d.Volumes[0].Size != 49340000 {
		t.Errorf("volúmenes: %+v", d.Volumes)
	}
}

func sampleReport() *Report {
	return &Report{
		Volume: Volume{Root: `C:\`, Total: 100, Free: 10},
		Categories: []Category{
			{ID: CatTemp, Tier: TierSafe, DefaultOn: true, Items: []Item{{ID: "t1", Bytes: 10, Op: Op{Kind: OpContents}}, {ID: "t2", Bytes: 5, Op: Op{Kind: OpContents}}}},
			{ID: CatBrowsers, Tier: TierSafe, DefaultOn: true, Blocked: "Chrome está abierto", Items: []Item{{ID: "b1", Bytes: 7}}},
			{ID: CatDockerBuild, Tier: TierSafe, DefaultOn: true, InDocker: true, Precision: Approx, Items: []Item{{ID: "d1", Bytes: 20, Op: Op{Kind: OpCommand, Command: CmdDockerBuildCache}}}},
			{ID: CatDockerCmp, Tier: TierSafe, DefaultOn: false, Precision: Approx, Items: []Item{{ID: "c1", Bytes: 30, Op: Op{Kind: OpCommand, Command: CmdDockerCompact}}}},
			{ID: CatInstallers, Tier: TierReview, Personal: true, Items: []Item{{ID: "i1", Bytes: 4, Personal: true, Op: Op{Kind: OpFile}}, {ID: "i2", Bytes: 6, Personal: true, TooBigForBin: true, Op: Op{Kind: OpFile}}}},
			{ID: CatLarge, Tier: TierDecide, PerItem: true, Personal: true, Items: []Item{
				{ID: "l1", Bytes: 100, Personal: true, Actions: []Action{ActDelete, ActMove, ActCompress}, Ratio: 0.5},
				{ID: "l2", Bytes: 50, Personal: true, Actions: []Action{ActDelete}},
			}},
			{ID: CatComponents, Tier: TierSafe, Precision: Unknown, Items: []Item{{ID: "w1"}}},
		},
		Targets:     []Volume{{Root: `D:\`}},
		BinCapacity: 1000,
	}
}

func TestEstimate(t *testing.T) {
	r := sampleReport()
	s := NewSelection(r)
	if s.Cats[CatBrowsers] {
		t.Error("una categoría bloqueada no se marca")
	}
	if !s.Cats[CatTemp] || !s.Cats[CatDockerBuild] || s.Cats[CatInstallers] || !s.Recycle || s.Dest != `D:\` {
		t.Errorf("selección inicial: %+v", s)
	}
	e := r.Estimate(s)
	if e.Now != 15 || e.InDocker != 20 || e.Bin != 0 {
		t.Errorf("sin compactar: %+v", e)
	}
	s.Cats[CatDockerCmp] = true
	e = r.Estimate(s)
	if e.Now != 15+20+30 || e.InDocker != 0 {
		t.Errorf("compactando: %+v", e)
	}
	s.Cats[CatInstallers] = true
	e = r.Estimate(s)
	// i2 no cabe en la Papelera: se salta, no se borra definitivamente.
	if e.Bin != 4 || e.Now != 65 || e.NoRoom != 1 || e.NoRoomBytes != 6 {
		t.Errorf("Papelera: %+v", e)
	}
	s.Recycle = false
	if e = r.Estimate(s); e.Bin != 0 || e.Now != 75 || e.NoRoom != 0 {
		t.Errorf("definitivo: %+v", e)
	}
	s.Recycle = true
	s.Items["l1"] = ActCompress
	s.Items["l2"] = ActDelete
	e = r.Estimate(s)
	if e.Now != 65+50 || e.Bin != 4+50 {
		t.Errorf("elementos: %+v", e)
	}
	s.Items["l1"] = ActMove
	if e = r.Estimate(s); e.Moved != 100 || e.Now != 165 {
		t.Errorf("mover: %+v", e)
	}
	s.Cats[CatComponents] = true
	if e = r.Estimate(s); e.Unknown != 1 {
		t.Errorf("desconocido: %+v", e)
	}
	r.DockerSparse = true
	delete(s.Cats, CatDockerCmp)
	if e = r.Estimate(s); e.InDocker != 0 {
		t.Errorf("disco disperso: %+v", e)
	}
}

func TestBuildPlan(t *testing.T) {
	r := sampleReport()
	s := NewSelection(r)
	s.Cats[CatDockerCmp] = true
	s.Cats[CatInstallers] = true
	s.Items["l1"] = ActMove
	s.Items["l2"] = ActUninstall // no está entre sus acciones: no entra
	p := r.BuildPlan(s)
	var ids []string
	for _, it := range p.Items {
		ids = append(ids, it.Item.ID)
	}
	got := strings.Join(ids, ",")
	if got != "t1,t2,d1,c1,l1,i1,i2" {
		t.Errorf("orden del plan: %s", got)
	}
	for _, it := range p.Items {
		switch it.Item.ID {
		case "i1":
			if !it.Recycle {
				t.Error("i1 debería ir a la Papelera")
			}
		case "i2":
			// No cabe en la Papelera, pero sigue marcado para ella: al
			// limpiar se salta (nunca se borra definitivamente sin pedirlo).
			if !it.Recycle {
				t.Error("i2 no debe pasar a borrarse definitivamente")
			}
		case "l1":
			if it.Dest != `D:\` || it.Action != ActMove {
				t.Errorf("l1: %+v", it)
			}
		}
	}
}

func TestPicksOverlap(t *testing.T) {
	h := strings.Repeat("ab", 32)
	r := &Report{Volume: Volume{Root: `C:\`}, Categories: []Category{
		{ID: CatIdle, PerItem: true, Items: []Item{
			{ID: "dir", Bytes: 100, Personal: true, Actions: []Action{ActDelete, ActMove}, Op: Op{Kind: OpDir, Path: `C:\Datos\Viejo`}},
		}},
		{ID: CatLarge, PerItem: true, Items: []Item{
			{ID: "in", Bytes: 40, Personal: true, Actions: []Action{ActDelete}, Op: Op{Kind: OpFile, Path: `C:\Datos\Viejo\a.iso`, Size: 1}},
			{ID: "out", Bytes: 30, Personal: true, Actions: []Action{ActDelete}, Op: Op{Kind: OpFile, Path: `C:\Datos\b.iso`, Size: 1}},
		}},
		{ID: CatInstallers, Items: []Item{
			{ID: "same", Bytes: 30, Personal: true, Op: Op{Kind: OpFile, Path: `C:\Datos\b.iso`, Size: 1}},
		}},
		{ID: CatDuplicates, PerItem: true, Items: []Item{
			{ID: "dup", Bytes: 5, Personal: true, Actions: []Action{ActDelete}, Op: Op{Kind: OpFile, Path: `C:\Fotos\x (1).jpg`, Size: 1, Keep: `C:\Datos\Viejo\x.jpg`, Hash: h}},
		}},
	}}
	s := Selection{Cats: map[string]bool{CatInstallers: true}, Items: map[string]Action{"dir": ActDelete, "in": ActDelete, "out": ActDelete, "dup": ActDelete}}
	e := r.Estimate(s)
	if e.Now != 130 {
		t.Errorf("sin solapes deberían ser 100+30: %+v", e)
	}
	for _, it := range r.BuildPlan(s).Items {
		if it.Item.ID == "in" || it.Item.ID == "dup" {
			t.Errorf("%s no debería estar en el plan", it.Item.ID)
		}
	}
	s.Items["dir"] = ActCompress
	if p := r.BuildPlan(s); len(p.Items) != 3 { // dir, out (o same) y dup (su copia se conserva)
		t.Errorf("con la carpeta comprimida: %d elementos", len(p.Items))
	}
}

func TestLowSpaceDue(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	vols := []Volume{
		{Root: `C:\`, Total: 500 * gib, Free: 3 * gib},
		{Root: `D:\`, Total: 2000 * gib, Free: 900 * gib},
		{Root: `E:\`, Total: 64 * gib, Free: 1 * gib, Removable: true},
	}
	st := LowSpaceState{}
	got := LowSpaceDue(vols, st, now)
	if len(got) != 1 || got[0].Root != `C:\` {
		t.Fatalf("solo C: debía avisarse: %+v", got)
	}
	if got := LowSpaceDue(vols, st, now.Add(3*time.Hour)); len(got) != 0 {
		t.Fatal("no debe repetirse el aviso el mismo día")
	}
	if got := LowSpaceDue(vols, st, now.Add(25*time.Hour)); len(got) != 1 {
		t.Fatal("al día siguiente debe volver a avisar")
	}
	// Un reloj que va hacia atrás no debe silenciar el aviso para siempre.
	st2 := LowSpaceState{`C:\`: now.Add(400 * 24 * time.Hour)}
	if got := LowSpaceDue(vols, st2, now); len(got) != 1 {
		t.Fatal("con una fecha futura guardada debía avisar")
	}
	p := filepath.Join(t.TempDir(), "x", "lowspace.json")
	if err := SaveLowSpace(p, st); err != nil {
		t.Fatal(err)
	}
	if back := LoadLowSpace(p); !back[`C:\`].Equal(st[`C:\`]) {
		t.Fatalf("no se recuperó el estado: %+v", back)
	}
	if back := LoadLowSpace(p + ".no"); len(back) != 0 {
		t.Fatal("sin archivo debía estar vacío")
	}
}

func TestLooseCopy(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Users\ana\Downloads\foto.jpg`:                true,
		`C:\Users\ana\Desktop\informe.pdf`:               true,
		`C:\Users\ana\Documents\informe - copia.pdf`:     true,
		`C:\Users\ana\Documents\web\views\img\fondo.png`: false,
		`C:\Users\ana\Documents\informe.pdf`:             false,
	} {
		if got := LooseCopy(p); got != want {
			t.Errorf("%s: %v, quería %v", p, got, want)
		}
	}
}

// La Papelera se llena: cuenta lo que ya tiene y lo que se le va enviando.
func TestEstimateBinFills(t *testing.T) {
	r := &Report{Volume: Volume{Root: `C:\`, Total: 1000}, BinCapacity: 100, Categories: []Category{
		{ID: CatRecycle, Items: []Item{{ID: "bin", Bytes: 30, Op: Op{Kind: OpRecycleBin}}}},
		{ID: CatLarge, PerItem: true, Personal: true, Items: []Item{
			{ID: "a", Bytes: 50, Personal: true, Actions: []Action{ActDelete}},
			{ID: "b", Bytes: 20, Personal: true, Actions: []Action{ActDelete}},
		}},
	}}
	s := Selection{Cats: map[string]bool{}, Items: map[string]Action{"a": ActDelete, "b": ActDelete}, Recycle: true}
	// Caben 90; ya hay 30: entra a (50) y b (20) ya no.
	if e := r.Estimate(s); e.Bin != 50 || e.NoRoom != 1 || e.NoRoomBytes != 20 || e.Now != 0 {
		t.Errorf("con la Papelera a medias: %+v", e)
	}
	// Si se vacía antes, caben los dos.
	s.Cats[CatRecycle] = true
	if e := r.Estimate(s); e.Bin != 70 || e.NoRoom != 0 || e.Now != 30 {
		t.Errorf("vaciándola antes: %+v", e)
	}
}

func TestDockerImages(t *testing.T) {
	id := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	imgs := []DockerImage{
		{ID: id("a"), Repository: "node", Tag: "18", Unique: 100},
		{ID: id("a"), Repository: "node", Tag: "lts", Unique: 100}, // misma imagen, otra etiqueta
		{ID: id("b"), Repository: "myapp", Tag: "dev", Containers: 1, Unique: 50},
		{ID: id("c"), Repository: "<none>", Tag: "<none>", Unique: 10}, // sin etiqueta: es de «sin etiqueta»
		{ID: id("d"), Repository: "repo", Tag: "<none>", Unique: 7},
	}
	got := UnusedImages(imgs)
	if len(got) != 2 || got[0].Bytes != 100 || strings.Join(got[0].Refs, ",") != "node:18,node:lts" || len(got[1].Refs) != 0 {
		t.Fatalf("imágenes sin usar: %+v", got)
	}
	for _, u := range got {
		gid, refs, err := DockerImageArg(u.Arg())
		if err != nil || gid != u.ID || len(refs) != len(u.Refs) {
			t.Errorf("%q: %v %v %v", u.Arg(), gid, refs, err)
		}
		if err := CheckOp(Op{Kind: OpCommand, Command: CmdDockerImage, Arg: u.Arg()}, Env{}, Volume{}); err != nil {
			t.Errorf("CheckOp: %v", err)
		}
	}
	for _, bad := range []string{"", "node:18", id("a") + " --force", id("a") + " -f", id("a") + " a;b", "sha256:abc", id("a") + " " + id("b")} {
		if _, _, err := DockerImageArg(bad); err == nil {
			t.Errorf("debería rechazar %q", bad)
		}
	}
	// Las imágenes se borran antes que los contenedores parados: así las
	// que estos usaban no quedan libres y no se borran sin estar en la lista.
	img := PlanItem{Item: Item{Op: Op{Kind: OpCommand, Command: CmdDockerImage}}}
	cont := PlanItem{Item: Item{Op: Op{Kind: OpCommand, Command: CmdDockerContainers}}}
	if stepOrder(img) >= stepOrder(cont) {
		t.Error("los contenedores deben ir después de las imágenes")
	}
}
