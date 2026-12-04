package space

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"appguard/internal/safety"
	"appguard/internal/wpath"
)

// Profile es un perfil de usuario del equipo.
type Profile struct {
	Dir  string // C:\Users\ana
	Name string // ana
	SID  string
}

// Env son las rutas del sistema con las que se generan y validan las
// ubicaciones conocidas. Se leen de nuevo justo antes de limpiar.
type Env struct {
	Roots    safety.Roots
	Profiles []Profile
	// LocalAppData del usuario que ejecuta AppGuard (Docker es por usuario).
	LocalAppData string
}

// Base es la carpeta de la que cuelga una ubicación conocida.
type Base int

const (
	BaseProfile     Base = iota // cada perfil de usuario
	BaseWindows                 // C:\Windows
	BaseProgramData             // C:\ProgramData
)

// Location es una carpeta de caché o temporal conocida. Las categorías
// «seguras» solo pueden borrar en estas ubicaciones, y solo de la forma
// indicada: es una lista cerrada, no una heurística.
type Location struct {
	Cat   string
	Label string // «Chrome», «Temporales»…
	Base  Base
	// Rel es relativa a la base; «*» es un segmento cualquiera (un perfil
	// del navegador, por ejemplo).
	Rel       string
	Kind      OpKind // OpContents u OpFiles
	Pattern   string // OpFiles: nombre con comodines
	Recursive bool   // OpFiles: también en subcarpetas
	MinAge    time.Duration
	// Procs: si alguno está abierto, no se limpia (y se dice por qué).
	Procs []string
	App   string
	// Marker: en una ruta con «*», el segmento solo vale si contiene este
	// archivo (p. ej. Preferences en un perfil de Chrome).
	Marker string
}

const day = 24 * time.Hour

// Categorías de ubicaciones conocidas.
const (
	CatRecycle      = "recycle"
	CatTemp         = "temp"
	CatThumbs       = "thumbs"
	CatDumps        = "dumps"
	CatWinUpdate    = "winupdate"
	CatDeliveryOpt  = "delivery"
	CatComponents   = "components"
	CatBrowsers     = "browsers"
	CatApps         = "apps"
	CatDevCache     = "devcache"
	CatDevStore     = "devstore"
	CatDockerBuild  = "docker-build"
	CatDockerDang   = "docker-dangling"
	CatDockerCmp    = "docker-compact"
	CatDockerImages = "docker-images"
	CatDockerCont   = "docker-containers"
	CatDockerVols   = "docker-volumes"
	CatRegen        = "regen"
	CatWindowsOld   = "windows-old"
	CatInstallers   = "installers"
	CatRestore      = "restore"
	CatLarge        = "large"
	CatIdle         = "idle"
	CatDuplicates   = "duplicates"
	CatHibernate    = "hibernate"
)

func chromium(app, base string, procs ...string) []Location {
	var out []Location
	for _, sub := range []string{"Cache", "Code Cache", "GPUCache"} {
		out = append(out, Location{Cat: CatBrowsers, Label: app, Base: BaseProfile, Rel: base + `\*\` + sub,
			Kind: OpContents, Procs: procs, App: app, Marker: "Preferences"})
	}
	for _, sub := range []string{"ShaderCache", "GrShaderCache", "GraphiteDawnCache"} {
		out = append(out, Location{Cat: CatBrowsers, Label: app, Base: BaseProfile, Rel: base + `\` + sub,
			Kind: OpContents, Procs: procs, App: app})
	}
	return out
}

func appCache(cat, app string, base string, subs []string, procs ...string) []Location {
	var out []Location
	for _, s := range subs {
		out = append(out, Location{Cat: cat, Label: app, Base: BaseProfile, Rel: base + `\` + s, Kind: OpContents, Procs: procs, App: app})
	}
	return out
}

// Locations es la lista cerrada de ubicaciones que se pueden limpiar.
func Locations() []Location {
	var l []Location
	add := func(xs ...Location) { l = append(l, xs...) }
	// Temporales: solo lo que lleva más de un día sin tocarse.
	add(Location{Cat: CatTemp, Label: "Temporales del usuario", Base: BaseProfile, Rel: `AppData\Local\Temp`, Kind: OpContents, MinAge: day},
		Location{Cat: CatTemp, Label: "Temporales de Windows", Base: BaseWindows, Rel: `Temp`, Kind: OpContents, MinAge: day})
	// Miniaturas (Windows las vuelve a crear).
	add(Location{Cat: CatThumbs, Label: "Miniaturas", Base: BaseProfile, Rel: `AppData\Local\Microsoft\Windows\Explorer`, Kind: OpFiles, Pattern: "thumbcache_*.db"})
	// Informes de errores y volcados de memoria de más de 3 días.
	dumpAge := 3 * day
	add(Location{Cat: CatDumps, Label: "Informes de errores", Base: BaseProgramData, Rel: `Microsoft\Windows\WER\ReportArchive`, Kind: OpContents, MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Informes de errores", Base: BaseProgramData, Rel: `Microsoft\Windows\WER\ReportQueue`, Kind: OpContents, MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Informes de errores", Base: BaseProgramData, Rel: `Microsoft\Windows\WER\Temp`, Kind: OpContents, MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Informes de errores", Base: BaseProfile, Rel: `AppData\Local\Microsoft\Windows\WER\ReportArchive`, Kind: OpContents, MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Informes de errores", Base: BaseProfile, Rel: `AppData\Local\Microsoft\Windows\WER\ReportQueue`, Kind: OpContents, MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Volcados de apps", Base: BaseProfile, Rel: `AppData\Local\CrashDumps`, Kind: OpFiles, Pattern: "*.dmp", MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Volcado de memoria", Base: BaseWindows, Rel: ``, Kind: OpFiles, Pattern: "MEMORY.DMP", MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Minivolcados", Base: BaseWindows, Rel: `Minidump`, Kind: OpFiles, Pattern: "*.dmp", MinAge: dumpAge},
		Location{Cat: CatDumps, Label: "Informes del núcleo", Base: BaseWindows, Rel: `LiveKernelReports`, Kind: OpFiles, Pattern: "*.dmp", Recursive: true, MinAge: dumpAge})
	// Descargas de Windows Update ya instaladas (más de 10 días).
	add(Location{Cat: CatWinUpdate, Label: "Descargas de Windows Update", Base: BaseWindows, Rel: `SoftwareDistribution\Download`, Kind: OpContents, MinAge: 10 * day})
	// Navegadores: solo las carpetas de caché, nunca cookies, historial ni
	// contraseñas. Con el navegador abierto no se tocan.
	add(chromium("Chrome", `AppData\Local\Google\Chrome\User Data`, "chrome.exe")...)
	add(chromium("Edge", `AppData\Local\Microsoft\Edge\User Data`, "msedge.exe")...)
	add(chromium("Brave", `AppData\Local\BraveSoftware\Brave-Browser\User Data`, "brave.exe")...)
	add(chromium("Vivaldi", `AppData\Local\Vivaldi\User Data`, "vivaldi.exe")...)
	add(appCache(CatBrowsers, "Opera", `AppData\Local\Opera Software\Opera Stable`, []string{"Cache", "Code Cache", "GPUCache"}, "opera.exe")...)
	add(appCache(CatBrowsers, "Opera GX", `AppData\Local\Opera Software\Opera GX Stable`, []string{"Cache", "Code Cache", "GPUCache"}, "opera.exe")...)
	add(Location{Cat: CatBrowsers, Label: "Firefox", Base: BaseProfile, Rel: `AppData\Local\Mozilla\Firefox\Profiles\*\cache2`,
		Kind: OpContents, Procs: []string{"firefox.exe"}, App: "Firefox"})
	// Apps de Electron y similares: solo sus cachés.
	add(appCache(CatApps, "Spotify", `AppData\Local\Spotify`, []string{"Storage", "Data"}, "spotify.exe")...)
	add(appCache(CatApps, "Discord", `AppData\Roaming\discord`, []string{"Cache", "Code Cache", "GPUCache"}, "discord.exe")...)
	add(appCache(CatApps, "Slack", `AppData\Roaming\Slack`, []string{"Cache", "Code Cache", "GPUCache"}, "slack.exe")...)
	add(appCache(CatApps, "Teams", `AppData\Roaming\Microsoft\Teams`, []string{"Cache", "Code Cache", "GPUCache"}, "teams.exe")...)
	add(appCache(CatApps, "Visual Studio Code", `AppData\Roaming\Code`, []string{"Cache", "CachedData", "Code Cache", "GPUCache", "CachedExtensionVSIXs"}, "code.exe")...)
	add(appCache(CatApps, "Steam", `AppData\Local\Steam`, []string{"htmlcache"}, "steam.exe", "steamwebhelper.exe")...)
	// Cachés de sombreadores de la tarjeta gráfica (se regeneran; lo que
	// esté en uso se salta).
	for _, s := range []string{`NVIDIA\DXCache`, `NVIDIA\GLCache`, `AMD\DxCache`, `AMD\DxcCache`, `AMD\GLCache`, `AMD\VkCache`, `D3DSCache`, `Intel\ShaderCache`} {
		add(Location{Cat: CatApps, Label: "Sombreadores de la gráfica", Base: BaseProfile, Rel: `AppData\Local\` + s, Kind: OpContents})
	}
	// Cachés de desarrollo: se descargan de nuevo si hacen falta.
	add(Location{Cat: CatDevCache, Label: "npm", Base: BaseProfile, Rel: `AppData\Local\npm-cache`, Kind: OpContents},
		Location{Cat: CatDevCache, Label: "Yarn", Base: BaseProfile, Rel: `AppData\Local\Yarn\Cache`, Kind: OpContents},
		Location{Cat: CatDevCache, Label: "pip", Base: BaseProfile, Rel: `AppData\Local\pip\cache`, Kind: OpContents},
		Location{Cat: CatDevCache, Label: "Go (compilación)", Base: BaseProfile, Rel: `AppData\Local\go-build`, Kind: OpContents},
		Location{Cat: CatDevCache, Label: "NuGet (HTTP)", Base: BaseProfile, Rel: `AppData\Local\NuGet\v3-cache`, Kind: OpContents},
		Location{Cat: CatDevCache, Label: "NuGet (plugins)", Base: BaseProfile, Rel: `AppData\Local\NuGet\plugins-cache`, Kind: OpContents})
	// Almacenes de paquetes: se recuperan, pero con una descarga al compilar.
	add(Location{Cat: CatDevStore, Label: "NuGet (paquetes)", Base: BaseProfile, Rel: `.nuget\packages`, Kind: OpContents},
		Location{Cat: CatDevStore, Label: "Gradle", Base: BaseProfile, Rel: `.gradle\caches`, Kind: OpContents},
		Location{Cat: CatDevStore, Label: "Maven", Base: BaseProfile, Rel: `.m2\repository`, Kind: OpContents},
		Location{Cat: CatDevStore, Label: "Cargo", Base: BaseProfile, Rel: `.cargo\registry\cache`, Kind: OpContents},
		Location{Cat: CatDevStore, Label: "Go (módulos)", Base: BaseProfile, Rel: `go\pkg\mod`, Kind: OpContents})
	return l
}

// Expand devuelve las rutas (con «*» sin resolver) de una ubicación en cada
// perfil o en su carpeta del sistema.
func (l Location) Expand(env Env) []string {
	var bases []string
	switch l.Base {
	case BaseProfile:
		for _, p := range env.Profiles {
			bases = append(bases, p.Dir)
		}
	case BaseWindows:
		bases = []string{env.Roots.SystemRoot}
	case BaseProgramData:
		bases = []string{env.Roots.ProgramData}
	}
	var out []string
	for _, b := range bases {
		if b == "" {
			continue
		}
		if l.Rel == "" {
			out = append(out, wpath.Norm(b))
		} else {
			out = append(out, wpath.Join(b, l.Rel))
		}
	}
	return out
}

// matchPattern compara una ruta con un patrón de Expand: mismos segmentos,
// «*» vale por uno cualquiera (que no sea «.» ni «..»).
func matchPattern(p, pattern string) bool {
	a, b := wpath.Split(p), wpath.Split(pattern)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if b[i] == "*" {
			if a[i] == "." || a[i] == ".." || strings.ContainsAny(a[i], `*?`) {
				return false
			}
			continue
		}
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// MatchName compara un nombre de archivo con un comodín (sin distinguir
// mayúsculas).
func MatchName(pattern, name string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err == nil && ok
}

func hasDotDot(p string) bool {
	for _, s := range wpath.Split(p) {
		if s == ".." || s == "." {
			return true
		}
	}
	return false
}

// systemFiles nunca se tocan como archivo personal.
var systemFiles = map[string]bool{
	"pagefile.sys": true, "hiberfil.sys": true, "swapfile.sys": true, "bootmgr": true,
	"bootnxt": true, "dumpstack.log": true, "dumpstack.log.tmp": true, "ntuser.dat": true,
	"desktop.ini": true,
}

// RegenDirs son carpetas que sus herramientas vuelven a crear.
var RegenDirs = map[string]string{
	"node_modules": "npm install la vuelve a crear",
	"target":       "cargo build la vuelve a crear",
	"obj":          "dotnet build la vuelve a crear",
	"library":      "Unity la reconstruye al abrir el proyecto",
	".venv":        "se vuelve a crear con pip install",
	"venv":         "se vuelve a crear con pip install",
	".gradle":      "Gradle la vuelve a crear",
}

var dockerVolumeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
var hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// inAppData indica si p está en el AppData de algún perfil.
func inAppData(p string, env Env) bool {
	for _, pr := range env.Profiles {
		if wpath.HasPrefix(p, wpath.Join(pr.Dir, "AppData")) {
			return true
		}
	}
	return false
}

// checkPersonal valida una ruta de un archivo o carpeta del usuario.
func checkPersonal(p string, env Env, vol Volume) error {
	r := env.Roots
	if !wpath.IsAbs(p) || hasDotDot(p) {
		return fmt.Errorf("ruta no válida: %q", p)
	}
	if vol.Root != "" && !wpath.HasPrefix(p, vol.Root) {
		return fmt.Errorf("%q no está en %s", p, vol.Letter())
	}
	if len(wpath.Split(p)) < 3 {
		return fmt.Errorf("ruta demasiado corta: %q", p)
	}
	for _, d := range []string{r.SystemRoot, r.ProgramFiles, r.ProgramFilesX86, r.ProgramData} {
		if d != "" && wpath.HasPrefix(p, d) {
			return fmt.Errorf("%q está en una carpeta del sistema o de programas", p)
		}
	}
	if inAppData(p, env) {
		return fmt.Errorf("%q está en los datos de una aplicación (AppData)", p)
	}
	if systemFiles[strings.ToLower(wpath.Base(p))] {
		return fmt.Errorf("%q es un archivo del sistema", p)
	}
	return safety.CheckDeletePath(p, r)
}

// CheckOp comprueba que una limpieza es segura. Se llama justo antes de
// ejecutarla, con las rutas del sistema recién leídas: lo que no está en la
// lista cerrada de ubicaciones, o no supera las salvaguardas, no se toca.
func CheckOp(op Op, env Env, vol Volume) error {
	r := env.Roots
	switch op.Kind {
	case OpContents, OpFiles:
		if !wpath.IsAbs(op.Path) || hasDotDot(op.Path) {
			return fmt.Errorf("ruta no válida: %q", op.Path)
		}
		if vol.Root != "" && !wpath.HasPrefix(op.Path, vol.Root) {
			return fmt.Errorf("%q no está en %s", op.Path, vol.Letter())
		}
		for _, l := range Locations() {
			if l.Kind != op.Kind || !strings.EqualFold(l.Pattern, op.Pattern) || op.MinAge < l.MinAge {
				continue
			}
			for _, pat := range l.Expand(env) {
				if matchPattern(op.Path, pat) {
					return nil
				}
			}
		}
		return fmt.Errorf("%q no es una ubicación de caché conocida", op.Path)
	case OpRecycleBin:
		if !wpath.IsAbs(op.Path) || len(wpath.Split(op.Path)) != 1 {
			return fmt.Errorf("la Papelera se vacía por unidad: %q", op.Path)
		}
		if vol.Root != "" && !wpath.Equal(op.Path, vol.Root) {
			return fmt.Errorf("%q no es %s", op.Path, vol.Letter())
		}
		return nil
	case OpFile:
		if err := checkPersonal(op.Path, env, vol); err != nil {
			return err
		}
		if op.Size <= 0 {
			return fmt.Errorf("falta el tamaño de %q", op.Path)
		}
		if op.Keep != "" {
			if wpath.Equal(op.Keep, op.Path) {
				return fmt.Errorf("la copia que se conserva es el mismo archivo: %q", op.Path)
			}
			if !wpath.IsAbs(op.Keep) || !hashRe.MatchString(op.Hash) {
				return fmt.Errorf("duplicado sin copia de referencia válida: %q", op.Path)
			}
		}
		return nil
	case OpDir:
		if r.SystemDrive != "" && wpath.Equal(op.Path, wpath.Join(r.SystemDrive, "Windows.old")) {
			if vol.Root != "" && !wpath.HasPrefix(op.Path, vol.Root) {
				return fmt.Errorf("%q no está en %s", op.Path, vol.Letter())
			}
			return nil
		}
		if err := checkPersonal(op.Path, env, vol); err != nil {
			return err
		}
		if op.Regen {
			if _, ok := RegenDirs[strings.ToLower(wpath.Base(op.Path))]; !ok {
				return fmt.Errorf("%q no es una carpeta que se regenere", op.Path)
			}
		}
		return nil
	case OpCommand:
		if !knownCommands[op.Command] {
			return fmt.Errorf("orden desconocida: %q", op.Command)
		}
		switch op.Command {
		case CmdDockerVolume:
			if !dockerVolumeRe.MatchString(op.Arg) {
				return fmt.Errorf("nombre de volumen de Docker no válido: %q", op.Arg)
			}
		case CmdDockerImage:
			if _, _, err := DockerImageArg(op.Arg); err != nil {
				return err
			}
		case CmdDockerCompact:
			if err := CheckDockerDisk(op.Arg, env); err != nil {
				return err
			}
		case CmdHibernateOff, CmdRestorePoints, CmdComponentCleanup:
			if r.SystemDrive != "" && vol.Root != "" && !wpath.Equal(vol.Root, r.SystemDrive) {
				return fmt.Errorf("solo se hace en el disco de Windows")
			}
		}
		return nil
	}
	return fmt.Errorf("limpieza desconocida: %q", op.Kind)
}

// DockerDisks son las rutas habituales del disco virtual de Docker Desktop
// (la nueva y la de versiones anteriores), relativas a %LOCALAPPDATA%.
var DockerDisks = []string{`Docker\wsl\disk\docker_data.vhdx`, `Docker\wsl\data\ext4.vhdx`}

// CheckDockerDisk valida la ruta del disco de Docker que se va a compactar.
func CheckDockerDisk(p string, env Env) error {
	if !wpath.IsAbs(p) || hasDotDot(p) || wpath.Ext(p) != ".vhdx" {
		return fmt.Errorf("disco de Docker no válido: %q", p)
	}
	var bases []string
	if env.LocalAppData != "" {
		bases = append(bases, env.LocalAppData)
	}
	for _, pr := range env.Profiles {
		bases = append(bases, wpath.Join(pr.Dir, `AppData\Local`))
	}
	for _, b := range bases {
		for _, d := range DockerDisks {
			if wpath.Equal(p, wpath.Join(b, d)) {
				return nil
			}
		}
	}
	return fmt.Errorf("%q no es el disco de Docker Desktop", p)
}

// ---------------------------------------------------------------------------
// Sugerencias

// Kind de archivo por su extensión.
type fileKind int

const (
	kindOther fileKind = iota
	kindDiskImage
	kindInstaller
	kindArchive
	kindVideo
	kindPhoto
	kindAudio
	kindVM
	kindText
	kindModel
)

var extKinds = map[string]fileKind{}

func init() {
	set := func(k fileKind, exts ...string) {
		for _, e := range exts {
			extKinds[e] = k
		}
	}
	set(kindDiskImage, ".iso", ".img")
	set(kindInstaller, ".exe", ".msi", ".msix", ".msixbundle", ".appx", ".appxbundle")
	set(kindArchive, ".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".zst")
	set(kindVideo, ".mp4", ".mkv", ".mov", ".avi", ".wmv", ".m4v", ".webm", ".mts", ".m2ts", ".flv", ".mpg", ".mpeg")
	set(kindPhoto, ".cr2", ".cr3", ".nef", ".arw", ".dng", ".raf", ".orf", ".rw2", ".psd", ".tif", ".tiff")
	set(kindAudio, ".wav", ".flac", ".aiff", ".aif")
	set(kindVM, ".vhd", ".vhdx", ".avhdx", ".vmdk", ".vdi", ".qcow2", ".vmem", ".vmsn")
	set(kindText, ".csv", ".tsv", ".log", ".txt", ".json", ".jsonl", ".ndjson", ".xml", ".sql", ".dump", ".bak")
	set(kindModel, ".gguf", ".safetensors", ".ckpt", ".onnx", ".pt", ".pth")
}

func kindOf(p string) fileKind { return extKinds[wpath.Ext(p)] }

// Compressible indica si tiene sentido ofrecer comprimir ese tipo de
// archivo (los ya comprimidos —vídeo, .zip, instaladores…— no ganan nada).
func Compressible(p string) bool {
	switch kindOf(p) {
	case kindText, kindOther, kindPhoto, kindAudio:
		switch wpath.Ext(p) {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".mp3", ".aac", ".ogg", ".m4a", ".pdf", ".docx", ".xlsx", ".pptx":
			return false
		}
		return true
	}
	return false
}

// IsMedia indica vídeo, fotos RAW o audio sin comprimir (mejor en otro disco).
func IsMedia(p string) bool {
	switch kindOf(p) {
	case kindVideo, kindPhoto, kindAudio:
		return true
	}
	return false
}

// FileFacts es lo que se sabe de un archivo grande para sugerir qué hacer.
type FileFacts struct {
	Path     string
	Size     int64
	LastUsed time.Time
	// Extracted: hay al lado una carpeta con el mismo nombre (un .zip ya
	// descomprimido).
	Extracted string
	// CanMove: hay otro disco con espacio; CanCompress: el sistema de
	// archivos lo admite.
	CanMove, CanCompress bool
	// Ratio estimado al comprimir (0 = sin medir).
	Ratio float64
}

// MinCompressRatio es el ahorro mínimo para sugerir comprimir.
const MinCompressRatio = 0.25

// SuggestFile propone qué hacer con un archivo grande, por qué, y las
// acciones que se pueden elegir.
func SuggestFile(f FileFacts, now time.Time) (Action, string, []Action) {
	k := kindOf(f.Path)
	if k == kindVM {
		return ActKeep, "Disco de una máquina virtual: muévelo o bórralo desde su programa", nil
	}
	var acts []Action
	acts = append(acts, ActDelete)
	if f.CanMove {
		acts = append(acts, ActMove)
	}
	canZip := f.CanCompress && Compressible(f.Path) && (f.Ratio == 0 || f.Ratio >= MinCompressRatio)
	if canZip {
		acts = append(acts, ActCompress)
	}
	if !f.LastUsed.IsZero() && now.Sub(f.LastUsed) < 30*day {
		return ActKeep, "Usado hace poco", acts
	}
	inDownloads := strings.Contains(strings.ToLower(wpath.Norm(f.Path)), `\downloads\`)
	switch {
	case k == kindArchive && f.Extracted != "":
		return ActDelete, "Ya está descomprimido en " + wpath.Base(f.Extracted), acts
	case (k == kindInstaller || k == kindDiskImage) && inDownloads:
		return ActDelete, "Instalador o imagen descargada: se puede volver a descargar", acts
	case k == kindModel:
		return ActKeep, "Modelo de IA descargado: se puede volver a bajar si lo borras", acts
	case (k == kindVideo || k == kindPhoto || k == kindAudio) && f.CanMove:
		return ActMove, "Multimedia sin usar en meses: mejor en otro disco", acts
	case k == kindText && canZip:
		return ActCompress, "Texto o datos: comprimido ocupa mucho menos y se abre igual", acts
	case (k == kindArchive || k == kindDiskImage) && f.CanMove:
		return ActMove, "Copia o imagen sin usar en meses: mejor en otro disco", acts
	}
	return ActKeep, "Sin sugerencia: decide tú", acts
}

// FolderFacts describe una carpeta pesada sin uso.
type FolderFacts struct {
	Path       string
	Size       int64
	LastUsed   time.Time
	Regen      string // motivo si es una carpeta que se regenera
	Program    string // nombre del programa instalado, si lo es
	MediaBytes int64  // vídeo, fotos y audio dentro
	ZipBytes   int64  // contenido que comprime bien
	CanMove    bool
	// CanCompress: el sistema de archivos lo admite.
	CanCompress bool
}

// SuggestFolder propone qué hacer con una carpeta pesada sin uso.
func SuggestFolder(f FolderFacts) (Action, string, []Action) {
	switch {
	case f.Program != "":
		return ActUninstall, "Es el programa «" + f.Program + "»: desinstálalo sin dejar rastro", []Action{ActUninstall}
	case f.Regen != "":
		return ActDelete, "Se regenera: " + f.Regen, []Action{ActDelete}
	}
	acts := []Action{ActDelete}
	if f.CanMove {
		acts = append(acts, ActMove)
	}
	if f.CanCompress && f.Size > 0 && f.ZipBytes*2 >= f.Size {
		acts = append(acts, ActCompress)
	}
	switch {
	case f.Size > 0 && f.MediaBytes*2 >= f.Size && f.CanMove:
		return ActMove, "Sobre todo vídeo o fotos: mejor en otro disco", acts
	case f.CanCompress && f.Size > 0 && f.ZipBytes*2 >= f.Size:
		return ActCompress, "Documentos y datos: comprimidos ocupan bastante menos", acts
	case f.CanMove:
		return ActMove, "Sin cambios en meses: puedes archivarla en otro disco", acts
	}
	return ActKeep, "Sin sugerencia: decide tú", acts
}

// ChooseKeeper elige, en un grupo de archivos idénticos, la copia que se
// conserva: la que no está en Descargas, el Escritorio o una carpeta
// temporal, la que no parece una copia («(1)», «copia») y, a igualdad, la
// más antigua (la original).
func ChooseKeeper(paths []string, created []time.Time) int {
	score := copyScore
	best := 0
	for i := 1; i < len(paths); i++ {
		si, sb := score(paths[i]), score(paths[best])
		switch {
		case si > sb:
			best = i
		case si == sb && i < len(created) && best < len(created) && !created[i].IsZero() &&
			(created[best].IsZero() || created[i].Before(created[best])):
			best = i
		case si == sb && i < len(created) && best < len(created) && created[i].Equal(created[best]) &&
			strings.ToLower(paths[i]) < strings.ToLower(paths[best]):
			best = i
		}
	}
	return best
}

// copyScore puntúa lo «suelta» que está una copia: negativo si está en
// Descargas, el Escritorio o una carpeta temporal, o si su nombre dice que
// es una copia.
func copyScore(p string) int {
	l := strings.ToLower(wpath.Norm(p))
	s := 0
	for _, bad := range []string{`\downloads\`, `\desktop\`, `\temp\`, `\tmp\`, `\escritorio\`, `\descargas\`} {
		if strings.Contains(l, bad) {
			s -= 2
		}
	}
	base := strings.ToLower(wpath.Base(p))
	for _, c := range []string{"(1)", "(2)", "(3)", " - copia", " - copy", "copia de ", "copy of "} {
		if strings.Contains(base, c) {
			s--
		}
	}
	return s
}

// LooseCopy indica si una copia duplicada está «suelta» (Descargas,
// Escritorio, temporal o con nombre de copia). Solo entonces se sugiere
// borrarla: dentro de una carpeta organizada (una web, unos datos de
// ejemplo…) algo puede usarla por su ruta aunque sea idéntica a otra.
func LooseCopy(p string) bool { return copyScore(p) < 0 }

// MonthsAgo es en qué mes (0 = los últimos 30 días … 11) cae t; -1 si es
// más antiguo o futuro.
func MonthsAgo(t, now time.Time) int {
	if t.IsZero() || t.After(now.Add(day)) {
		return -1
	}
	m := int(now.Sub(t) / (30 * day))
	if m > 11 {
		return -1
	}
	return m
}

// IsLow indica que a un disco le queda poco espacio: menos de 5 GB, o menos
// del 10 % y menos de 25 GB.
func IsLow(total, free int64) bool {
	if total <= 0 {
		return false
	}
	const gb = 1 << 30
	if free < 5*gb {
		return true
	}
	return free*10 < total && free < 25*gb
}

// contains indica si a está en as.
func contains(as []Action, a Action) bool {
	for _, x := range as {
		if x == a {
			return true
		}
	}
	return false
}
