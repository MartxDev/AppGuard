package space

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const gib = int64(1) << 30

func gb(x float64) int64 { return int64(x * float64(gib)) }

// DemoVolumes son los discos del modo de demostración.
func DemoVolumes() []Volume {
	return []Volume{
		{Root: `C:\`, Label: "Windows", FS: "NTFS", Media: "SSD", Total: 476 * gib, Free: gb(40.8), Cluster: 4096, System: true},
		{Root: `D:\`, Label: "Datos", FS: "NTFS", Media: "HDD", Total: 1863 * gib, Free: 1126 * gib, Cluster: 4096},
		{Root: `E:\`, Label: "USB", FS: "exFAT", Media: "USB", Total: 58 * gib, Free: gb(51.2), Cluster: 32768, Removable: true},
	}
}

// DemoReport es un análisis de ejemplo (para el modo de demostración y las
// capturas de la interfaz): no corresponde a ningún equipo real.
func DemoReport(root string, mode Mode, now time.Time) *Report {
	var vol Volume
	for _, v := range DemoVolumes() {
		if strings.EqualFold(v.Root, root) {
			vol = v
		}
	}
	if vol.Root == "" {
		vol = DemoVolumes()[0]
	}
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	r := &Report{Volume: vol, Mode: mode, Started: now.Add(-38 * time.Second), Ended: now, Files: 412_331, BinCapacity: vol.Total / 20}
	for _, v := range DemoVolumes() {
		if v.Root != vol.Root && !v.Removable {
			r.Targets = append(r.Targets, v)
		}
	}
	if vol.Root != `C:\` {
		// Un disco de datos: solo la Papelera y lo personal.
		r.Categories = append(r.Categories, NewCategory(CatRecycle, []Item{{ID: CatRecycle, Label: "Papelera de " + vol.Letter(), Bytes: gb(1.3), Files: 87,
			Op: Op{Kind: OpRecycleBin, Path: vol.Root}}}))
		if mode == Full {
			r.Categories = append(r.Categories, NewCategory(CatLarge, []Item{
				demoFile(CatLarge, vol.Letter()+`\Copias\equipo-2021.vhdx`, 88, ago(900), ActKeep, "Disco de una máquina virtual: muévelo o bórralo desde su programa", nil, 0),
				demoFile(CatLarge, vol.Letter()+`\Películas\Vacaciones 2019.mkv`, 6.4, ago(1400), ActKeep, "Sin sugerencia: decide tú", []Action{ActDelete}, 0),
			}))
		}
		r.Scanned = vol.Used()
		return r
	}
	loc := func(cat, label, path string, size float64, files int, owner string, kind OpKind, pattern string, age time.Duration) Item {
		return Item{Label: label, Path: path, Bytes: gb(size), Files: files, Owner: owner, LastUsed: ago(3),
			ID: cat + ":" + strings.ToLower(path),
			Op: Op{Kind: kind, Path: path, Pattern: pattern, MinAge: age}}
	}
	cmd := func(cat, label, detail string, size float64, c, arg string) Item {
		return Item{ID: cat + ":" + c + arg, Label: label, Detail: detail, Bytes: gb(size), Op: Op{Kind: OpCommand, Command: c, Arg: arg}}
	}
	add := func(c Category) { r.Categories = append(r.Categories, c) }
	add(NewCategory(CatRecycle, []Item{{ID: CatRecycle, Label: "Papelera de C:", Detail: "ana 2,7 GB · pablo 512 MB", Bytes: gb(3.2), Files: 412,
		Op: Op{Kind: OpRecycleBin, Path: `C:\`}}}))
	add(NewCategory(CatTemp, []Item{
		loc(CatTemp, "Temporales del usuario", `C:\Users\ana\AppData\Local\Temp`, 3.9, 18_230, "", OpContents, "", day),
		loc(CatTemp, "Temporales de Windows", `C:\Windows\Temp`, 0.7, 2_114, "", OpContents, "", day),
		loc(CatTemp, "Temporales del usuario", `C:\Users\pablo\AppData\Local\Temp`, 0.2, 940, "pablo", OpContents, "", day),
	}))
	brow := NewCategory(CatBrowsers, []Item{
		loc(CatBrowsers, "Chrome (Default) · Cache", `C:\Users\ana\AppData\Local\Google\Chrome\User Data\Default\Cache`, 1.1, 9_120, "", OpContents, "", 0),
		loc(CatBrowsers, "Chrome (Default) · Code Cache", `C:\Users\ana\AppData\Local\Google\Chrome\User Data\Default\Code Cache`, 0.5, 3_410, "", OpContents, "", 0),
		loc(CatBrowsers, "Firefox (default-release) · cache2", `C:\Users\ana\AppData\Local\Mozilla\Firefox\Profiles\x1.default-release\cache2`, 0.4, 4_002, "", OpContents, "", 0),
	})
	brow.Note = "Edge está abierto: su caché no se incluye. Ciérralo y vuelve a analizar."
	add(brow)
	add(NewCategory(CatApps, []Item{
		loc(CatApps, "Spotify · Storage", `C:\Users\ana\AppData\Local\Spotify\Storage`, 1.4, 1_020, "", OpContents, "", 0),
		loc(CatApps, "Sombreadores de la gráfica", `C:\Users\ana\AppData\Local\NVIDIA\DXCache`, 0.8, 410, "", OpContents, "", 0),
		loc(CatApps, "Discord · Cache", `C:\Users\ana\AppData\Roaming\discord\Cache`, 0.5, 2_830, "", OpContents, "", 0),
	}))
	add(NewCategory(CatDevCache, []Item{
		loc(CatDevCache, "npm", `C:\Users\ana\AppData\Local\npm-cache`, 1.9, 41_200, "", OpContents, "", 0),
		loc(CatDevCache, "pip", `C:\Users\ana\AppData\Local\pip\cache`, 0.5, 3_100, "", OpContents, "", 0),
		loc(CatDevCache, "Go (compilación)", `C:\Users\ana\AppData\Local\go-build`, 0.4, 12_800, "", OpContents, "", 0),
	}))
	add(NewCategory(CatThumbs, []Item{loc(CatThumbs, "Miniaturas", `C:\Users\ana\AppData\Local\Microsoft\Windows\Explorer`, 0.6, 9, "", OpFiles, "thumbcache_*.db", 0)}))
	add(NewCategory(CatDumps, []Item{
		loc(CatDumps, "Volcado de memoria", `C:\Windows`, 1.6, 1, "", OpFiles, "MEMORY.DMP", 3*day),
		loc(CatDumps, "Informes de errores", `C:\ProgramData\Microsoft\Windows\WER\ReportArchive`, 0.5, 212, "", OpContents, "", 3*day),
	}))
	add(NewCategory(CatWinUpdate, []Item{loc(CatWinUpdate, "Descargas de Windows Update", `C:\Windows\SoftwareDistribution\Download`, 1.4, 820, "", OpContents, "", 10*day)}))
	add(NewCategory(CatDeliveryOpt, []Item{cmd(CatDeliveryOpt, "Caché de Optimización de distribución", "", 1.4, CmdDeliveryOpt, "")}))
	add(NewCategory(CatComponents, []Item{cmd(CatComponents, "Almacén de componentes (WinSxS)", "DISM /StartComponentCleanup", 0, CmdComponentCleanup, "")}))
	add(NewCategory(CatDockerBuild, []Item{cmd(CatDockerBuild, "Caché de docker build", "104 entradas", 7.8, CmdDockerBuildCache, "")}))
	add(NewCategory(CatDockerDang, []Item{cmd(CatDockerDang, "16 imágenes <none>", "", 4.1, CmdDockerDangling, "")}))
	var imgs []Item
	for i, im := range []struct {
		ref  string
		size float64
	}{{"tensorflow/tensorflow:2.12.0-gpu", 5.8}, {"mcr.microsoft.com/dotnet/sdk:6.0", 1.6}, {"node:18-bullseye", 1.1}, {"postgres:14", 0.4}, {"redis:7", 0.1}} {
		id := fmt.Sprintf("sha256:%064x", i+1)
		imgs = append(imgs, cmd(CatDockerImages, im.ref, "", im.size, CmdDockerImage, id+" "+im.ref))
	}
	add(NewCategory(CatDockerImages, imgs))
	add(NewCategory(CatDockerCont, []Item{cmd(CatDockerCont, "6 contenedores parados", "", 1.1, CmdDockerContainers, "")}))
	disk := `C:\Users\ana\AppData\Local\Docker\wsl\disk\docker_data.vhdx`
	add(NewCategory(CatDockerCmp, []Item{{ID: CatDockerCmp, Label: "Disco virtual de Docker", Path: disk, Detail: "Ocupa 62 GB en Windows", Bytes: gb(6.2),
		Op: Op{Kind: OpCommand, Command: CmdDockerCompact, Arg: disk}}}))
	add(NewCategory(CatDevStore, []Item{
		loc(CatDevStore, "Gradle", `C:\Users\ana\.gradle\caches`, 1.5, 22_000, "", OpContents, "", 0),
		loc(CatDevStore, "NuGet (paquetes)", `C:\Users\ana\.nuget\packages`, 1.1, 30_100, "", OpContents, "", 0),
	}))
	add(NewCategory(CatWindowsOld, []Item{{ID: CatWindowsOld, Label: "Windows.old", Path: `C:\Windows.old`, Bytes: gb(18.9), Files: 201_442, LastUsed: ago(41),
		Op: Op{Kind: OpDir, Path: `C:\Windows.old`}}}))
	add(NewCategory(CatInstallers, []Item{
		demoPersonal(CatInstallers, `C:\Users\ana\Downloads\android-studio-2024.1.exe`, 1.2, ago(700)),
		demoPersonal(CatInstallers, `C:\Users\ana\Downloads\OfficeSetup.exe`, 0.4, ago(500)),
		demoPersonal(CatInstallers, `C:\Users\ana\Downloads\VSCodeUserSetup-x64.exe`, 0.1, ago(200)),
	}))
	add(NewCategory(CatRestore, []Item{cmd(CatRestore, "3 puntos de restauración (se conserva el último)", "Punto automático", 5.0, CmdRestorePoints, "")}))
	vols := []Item{}
	for _, v := range []struct {
		name string
		size float64
	}{{"pg-data-tienda", 1.9}, {"redis-cache", 0.3}, {"minio-dev", 0.2}} {
		it := cmd(CatDockerVols, v.name, "", v.size, CmdDockerVolume, v.name)
		it.Actions, it.Suggest, it.Reason = []Action{ActDelete}, ActKeep, "Puede tener datos que no están en otro sitio"
		vols = append(vols, it)
	}
	add(NewCategory(CatDockerVols, vols))
	add(NewCategory(CatHibernate, []Item{cmd(CatHibernate, "hiberfil.sys", "", 12.7, CmdHibernateOff, "")}))
	if mode == Full {
		add(NewCategory(CatRegen, []Item{
			demoRegen(`C:\Users\ana\Proyectos\tienda-web\node_modules`, 1.6, ago(200), "npm install la vuelve a crear"),
			demoRegen(`C:\Users\ana\Proyectos\tfg-app\node_modules`, 1.2, ago(320), "npm install la vuelve a crear"),
			demoRegen(`C:\Users\ana\Proyectos\juego-unity\Library`, 6.7, ago(400), "Unity la reconstruye al abrir el proyecto"),
		}))
		add(NewCategory(CatLarge, []Item{
			demoFile(CatLarge, `C:\Users\ana\Downloads\Win11_24H2_Spanish_x64.iso`, 5.8, ago(420), ActDelete, "Instalador o imagen descargada: se puede volver a descargar", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\VMs\Hyper-V\ubuntu-dev\ubuntu-dev.vhdx`, 24.6, ago(210), ActKeep, "Disco de una máquina virtual: muévelo o bórralo desde su programa", nil, 0),
			demoFile(CatLarge, `C:\Users\ana\Videos\OBS\2025-06-14 directo.mkv`, 8.2, ago(520), ActMove, "Multimedia sin usar en meses: mejor en otro disco", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\Users\ana\Videos\Proyectos\render-final-v3.mov`, 6.0, ago(400), ActMove, "Multimedia sin usar en meses: mejor en otro disco", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\Users\ana\Downloads\fotos-boda.zip`, 4.4, ago(730), ActDelete, "Ya está descomprimido en fotos-boda", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\Users\ana\Documents\Copias\backup-servidor-2024.7z`, 3.6, ago(300), ActMove, "Copia o imagen sin usar en meses: mejor en otro disco", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\Users\ana\Documents\Datos\ventas-2019-2023.csv`, 3.1, ago(330), ActCompress, "Texto o datos: comprimido ocupa mucho menos y se abre igual", []Action{ActDelete, ActMove, ActCompress}, 0.6),
			demoFile(CatLarge, `C:\Users\ana\Desktop\grabacion-reunion.mp4`, 2.7, ago(20), ActKeep, "Usado hace poco", []Action{ActDelete, ActMove}, 0),
			demoFile(CatLarge, `C:\Users\ana\Downloads\Office2021.img`, 2.4, ago(730), ActDelete, "Instalador o imagen descargada: se puede volver a descargar", []Action{ActDelete, ActMove}, 0),
		}))
		add(NewCategory(CatIdle, []Item{
			demoIdle(`C:\Program Files (x86)\Steam\steamapps\common\Juego abandonado`, 31.2, ago(240), ActUninstall, "Es el programa «Juego abandonado»: desinstálalo sin dejar rastro", []Action{ActUninstall}, "Juego abandonado", 0),
			demoIdle(`C:\Users\ana\Videos\Proyectos-edicion`, 22.4, ago(420), ActMove, "Sobre todo vídeo o fotos: mejor en otro disco", []Action{ActDelete, ActMove}, "", 0),
			demoIdle(`C:\Users\ana\Documents\Universidad\TFG-2023`, 9.8, ago(570), ActCompress, "Documentos y datos: comprimidos ocupan bastante menos", []Action{ActDelete, ActMove, ActCompress}, "", 0.4),
			demoIdle(`C:\Users\ana\Pictures\Exportaciones 2022`, 5.9, ago(690), ActMove, "Sobre todo vídeo o fotos: mejor en otro disco", []Action{ActDelete, ActMove}, "", 0),
		}))
		h := strings.Repeat("ab", 32)
		dup := func(p, keep string, size float64) Item {
			it := demoFile(CatDuplicates, p, size, ago(200), ActDelete, "Copia idéntica: se conserva "+keep, []Action{ActDelete}, 0)
			it.Detail = "Igual que " + keep
			it.Op.Keep, it.Op.Hash = keep, h
			return it
		}
		add(NewCategory(CatDuplicates, []Item{
			dup(`C:\Users\ana\Downloads\curso-react.mp4`, `C:\Users\ana\Videos\curso-react.mp4`, 1.8),
			dup(`C:\Users\ana\Downloads\IMG_2023_0412 (1).jpg`, `C:\Users\ana\Pictures\IMG_2023_0412.jpg`, 0.01),
			dup(`C:\Users\ana\Desktop\presupuesto - copia.xlsx`, `C:\Users\ana\Documents\presupuesto.xlsx`, 0.002),
		}))
		r.Scanned = vol.Used() - 30*gib
	}
	r.Warnings = []string{"Docker Desktop: lo que se borra dentro solo vuelve a C: al compactar su disco."}
	SortCategories(r.Categories)
	return r
}

func demoPersonal(cat, p string, size float64, used time.Time) Item {
	return Item{ID: cat + ":" + strings.ToLower(p), Label: baseName(p), Path: p, Detail: dirName(p), Bytes: gb(size), Files: 1, LastUsed: used,
		Personal: true, Op: Op{Kind: OpFile, Path: p, Size: gb(size), ModTime: used}}
}

func demoFile(cat, p string, size float64, used time.Time, sug Action, why string, acts []Action, ratio float64) Item {
	it := demoPersonal(cat, p, size, used)
	it.Suggest, it.Reason, it.Actions, it.Ratio = sug, why, acts, ratio
	it.TooBigForBin = it.Bytes > 23*gib
	return it
}

func demoRegen(p string, size float64, used time.Time, why string) Item {
	return Item{ID: CatRegen + ":" + strings.ToLower(p), Label: baseName(dirName(p)) + `\` + baseName(p), Path: p, Detail: why,
		Bytes: gb(size), Files: int(size * 40000), LastUsed: used, Op: Op{Kind: OpDir, Path: p, Regen: true, ModTime: used}}
}

func demoIdle(p string, size float64, used time.Time, sug Action, why string, acts []Action, prog string, ratio float64) Item {
	it := Item{ID: CatIdle + ":" + strings.ToLower(p), Label: baseName(p), Path: p, Detail: dirName(p), Bytes: gb(size), Files: int(size * 900),
		LastUsed: used, Suggest: sug, Reason: why, Actions: acts, Program: prog, Ratio: ratio, Personal: prog == "",
		TooBigForBin: gb(size) > 23*gib, Op: Op{Kind: OpDir, Path: p, ModTime: used}}
	if strings.Contains(p, "Steam") {
		it.Activity = [12]uint16{3, 2, 1, 1}
	}
	return it
}

func baseName(p string) string {
	if i := strings.LastIndex(p, `\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func dirName(p string) string {
	if i := strings.LastIndex(p, `\`); i > 0 {
		return p[:i]
	}
	return p
}

// DemoClean simula la limpieza de un plan: cada paso tarda un poco y el
// resultado coincide con lo estimado.
func DemoClean(ctx context.Context, plan Plan, opts CleanOptions, wait func(time.Duration)) Result {
	var res Result
	dry, log := opts.Dry, opts.Log
	if log == nil {
		log = func(bool, string) {}
	}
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
		wait(time.Duration(150+len(pi.Item.Label)*3) * time.Millisecond)
		if pi.Recycle && pi.Item.TooBigForBin {
			res.Skipped = append(res.Skipped, label(pi)+": no cabe en la Papelera")
			res.Steps[si].Errors++
			log(false, "✗ No se toca "+label(pi)+": no cabe en la Papelera")
			continue
		}
		b := itemBytes(pi.Item, pi.Action)
		out := outcomeFor(pi, b)
		res.Steps[si].Bytes += b
		res.Steps[si].Files += max(1, pi.Item.Files)
		res.Files += max(1, pi.Item.Files)
		switch {
		case pi.Recycle:
			res.ToBin += b
		case pi.Action == ActMove:
			res.Moved += b
			res.Counted += b
		default:
			res.Counted += b
			if catalog[pi.Category].InDocker {
				res.InDocker += b
			}
		}
		if dry {
			log(true, "✓ [SIMULACIÓN] "+out)
		} else {
			log(true, "✓ "+out)
		}
	}
	if opts.Item != nil {
		opts.Item(len(plan.Items))
	}
	if !dry {
		res.Freed = res.Counted - res.InDocker
	}
	return res
}

func outcomeFor(pi PlanItem, b int64) string {
	name := label(pi)
	switch {
	case pi.Recycle:
		return fmt.Sprintf("A la Papelera %s — %s", name, fmtBytes(b))
	case pi.Action == ActMove:
		return fmt.Sprintf("Movido %s a %s — %s", name, pi.Dest, fmtBytes(b))
	case pi.Action == ActCompress:
		return fmt.Sprintf("Comprimido %s — %s menos", name, fmtBytes(b))
	}
	return fmt.Sprintf("Borrado %s — %s", name, fmtBytes(b))
}
