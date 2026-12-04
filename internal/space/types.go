// Package space analiza un disco y libera espacio: separa lo que se puede
// borrar sin riesgo (cachés, temporales…) de lo que conviene revisar y de lo
// que solo decide el usuario (archivos grandes, carpetas sin uso,
// duplicados), estima cuánto baja de verdad el disco y lo limpia.
//
// Los tipos, las reglas de seguridad y la estimación son lógica pura (con
// tests); el análisis y la limpieza están en los archivos *_windows.go.
package space

import (
	"time"
)

// Tier es el nivel de un hallazgo: decide si viene marcado y cómo se borra.
type Tier int

const (
	// TierSafe: se regenera solo o ya no sirve. Viene marcado.
	TierSafe Tier = iota
	// TierReview: se recupera, pero cuesta una descarga o volver a instalar.
	TierReview
	// TierDecide: son datos del usuario; nada viene marcado.
	TierDecide
)

// Name es el nombre del nivel.
func (t Tier) Name() string {
	switch t {
	case TierSafe:
		return "Seguro"
	case TierReview:
		return "Revisar"
	}
	return "Tú decides"
}

// Precision indica de dónde sale la cifra de una categoría.
type Precision int

const (
	// Exact: sumado archivo a archivo (tamaño en disco).
	Exact Precision = iota
	// Approx: lo calcula otra herramienta (Docker, VSS…).
	Approx
	// Unknown: no se puede saber hasta terminar; se mide al acabar.
	Unknown
)

// Mode es el tipo de análisis.
type Mode int

const (
	// Quick mira solo las ubicaciones conocidas (cachés, temporales…).
	Quick Mode = iota
	// Full recorre todo el disco: además, archivos grandes, carpetas sin
	// uso, duplicados y carpetas que se regeneran.
	Full
)

// Action es lo que el usuario decide hacer con un elemento.
type Action string

const (
	ActKeep      Action = "keep"      // no tocar
	ActDelete    Action = "delete"    // borrar (lo personal va a la Papelera si así se elige)
	ActMove      Action = "move"      // mover a otro disco
	ActCompress  Action = "compress"  // compresión NTFS (se sigue abriendo igual)
	ActUninstall Action = "uninstall" // es un programa: se desinstala con Desinstalar limpio
)

// Label es el texto de la acción en la interfaz.
func (a Action) Label() string {
	switch a {
	case ActDelete:
		return "Borrar"
	case ActMove:
		return "Mover"
	case ActCompress:
		return "Comprimir"
	case ActUninstall:
		return "Desinstalar"
	}
	return "Mantener"
}

// OpKind es cómo se limpia un elemento. CheckOp valida cada una antes de
// ejecutarla, con las rutas del sistema leídas en ese momento.
type OpKind string

const (
	// OpContents borra el contenido de una carpeta de caché conocida (solo
	// lo que tenga más de MinAge); la carpeta en sí se conserva.
	OpContents OpKind = "contents"
	// OpFiles borra los archivos de una carpeta conocida cuyo nombre cumple
	// Pattern y tienen más de MinAge (thumbcache_*.db, *.dmp…).
	OpFiles OpKind = "files"
	// OpFile es un archivo concreto (personal o un volcado suelto).
	OpFile OpKind = "file"
	// OpDir es una carpeta concreta (node_modules, Windows.old, una carpeta
	// sin uso).
	OpDir OpKind = "dir"
	// OpRecycleBin vacía la Papelera de una unidad (todas las cuentas).
	OpRecycleBin OpKind = "recyclebin"
	// OpCommand ejecuta una orden fija (Docker, DISM, powercfg…).
	OpCommand OpKind = "command"
)

// Órdenes fijas que puede ejecutar OpCommand.
const (
	CmdDockerBuildCache = "docker-build-cache"
	CmdDockerDangling   = "docker-dangling"
	CmdDockerImage      = "docker-image" // Arg: «ID etiqueta…» de una imagen sin usar (ver DockerImageArg)
	CmdDockerContainers = "docker-containers"
	CmdDockerVolume     = "docker-volume" // Arg: nombre del volumen
	CmdDockerCompact    = "docker-compact"
	CmdComponentCleanup = "dism-component-cleanup"
	CmdDeliveryOpt      = "delivery-optimization"
	CmdHibernateOff     = "hibernate-off"
	CmdRestorePoints    = "restore-points" // borra todos menos el más reciente
)

var knownCommands = map[string]bool{
	CmdDockerBuildCache: true, CmdDockerDangling: true, CmdDockerImage: true,
	CmdDockerContainers: true, CmdDockerVolume: true, CmdDockerCompact: true,
	CmdComponentCleanup: true, CmdDeliveryOpt: true, CmdHibernateOff: true, CmdRestorePoints: true,
}

// Op describe una limpieza concreta.
type Op struct {
	Kind    OpKind        `json:"kind"`
	Path    string        `json:"path,omitempty"`
	Pattern string        `json:"pattern,omitempty"`
	MinAge  time.Duration `json:"minAge,omitempty"`
	// Size y ModTime son los del archivo al analizarlo: si cambian, no se
	// toca (alguien lo ha usado entretanto).
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"modTime,omitempty"`
	Command string    `json:"command,omitempty"`
	Arg     string    `json:"arg,omitempty"`
	// Keep es, en un duplicado, la copia que se conserva; Hash, el SHA-256
	// de su contenido. Antes de borrar se comprueba que ambas siguen igual.
	Keep string `json:"keep,omitempty"`
	Hash string `json:"hash,omitempty"`
	// Regen indica una carpeta que se regenera (node_modules, target…).
	Regen bool `json:"regen,omitempty"`
}

// Item es un elemento de una categoría.
type Item struct {
	ID       string
	Label    string // texto principal (nombre del archivo, «Chrome · Default»…)
	Path     string // ruta que se enseña (puede estar vacía)
	Detail   string // texto secundario
	Bytes    int64  // lo que se libera en el disco al limpiarlo (estimado)
	Files    int
	LastUsed time.Time
	Owner    string // usuario del perfil, si es de otro
	// Suggest es la acción que propone AppGuard y Reason, por qué.
	Suggest Action
	Reason  string
	// Actions son las acciones posibles (además de mantener) en las
	// categorías que se deciden elemento a elemento.
	Actions []Action
	// Ratio es la parte que se ahorra al comprimir (0..1).
	Ratio float64
	// Personal: es un archivo del usuario (va a la Papelera por defecto).
	Personal bool
	// TooBigForBin: no cabe en la Papelera; con la Papelera elegida no se
	// borra (se salta).
	TooBigForBin bool
	// Program es la clave de desinstalación si la carpeta es un programa
	// instalado (la acción es Desinstalar limpio).
	Program string
	// Activity cuenta los cambios por mes (0 = este mes … 11 = hace 11).
	Activity [12]uint16
	Op       Op
}

// Category agrupa los elementos de un tipo.
type Category struct {
	ID        string
	Tier      Tier
	Group     string // Windows, Apps, Desarrollo, Docker, Personal
	Title     string
	Desc      string
	Note      string // lo que conviene saber antes de marcarla
	Icon      string // nombre del icono en la interfaz
	Precision Precision
	Items     []Item
	DefaultOn bool
	// PerItem: se decide elemento a elemento en su propia pantalla.
	PerItem bool
	// Personal: sus elementos son archivos del usuario.
	Personal bool
	// InDocker: lo que libera queda dentro del disco virtual de Docker
	// hasta compactarlo.
	InDocker bool
	// Blocked explica por qué no se puede limpiar ahora (p. ej. el
	// navegador está abierto). Se enseña, pero no se puede marcar.
	Blocked string
	// Slow avisa de que tarda (DISM).
	Slow bool
}

// Bytes suma lo que liberan sus elementos.
func (c *Category) Bytes() int64 {
	var n int64
	for _, it := range c.Items {
		n += it.Bytes
	}
	return n
}

// Files suma los archivos de sus elementos.
func (c *Category) Files() int {
	n := 0
	for _, it := range c.Items {
		n += it.Files
	}
	return n
}

// Volume es un disco (una letra de unidad).
type Volume struct {
	Root    string // "C:\"
	Label   string
	FS      string // NTFS, ReFS, FAT32…
	Media   string // SSD, HDD, USB o ""
	Total   int64
	Free    int64
	Cluster int64 // tamaño del clúster
	System  bool  // tiene Windows
	// Removable: extraíble (USB, tarjeta).
	Removable bool
}

// Letter es "C:".
func (v Volume) Letter() string {
	if len(v.Root) >= 2 {
		return v.Root[:2]
	}
	return v.Root
}

// Used es lo ocupado.
func (v Volume) Used() int64 { return v.Total - v.Free }

// ScanOptions configura un análisis.
type ScanOptions struct {
	Root string // "C:\"
	Mode Mode
	// Programs son las carpetas de los programas instalados: una carpeta
	// sin uso que sea un programa se propone desinstalar, no borrar.
	Programs []ProgramDir
}

// ProgramDir es la carpeta de un programa instalado.
type ProgramDir struct {
	Dir  string
	Name string
}

// Phase es una fase del análisis.
type Phase struct {
	Name  string
	Found int64 // lo encontrado en esa fase
	Done  bool
}

// Progress es lo que el análisis cuenta mientras trabaja.
type Progress struct {
	Phases  []Phase
	Current int   // fase en curso
	Files   int64 // archivos vistos
	Bytes   int64 // bytes recorridos
	Found   int64 // liberable encontrado hasta ahora
	Path    string
}

// Report es el resultado de un análisis.
type Report struct {
	Volume     Volume
	Mode       Mode
	Started    time.Time
	Ended      time.Time
	Files      int64 // archivos recorridos
	Scanned    int64 // bytes recorridos (análisis completo)
	Categories []Category
	Warnings   []string
	// Targets son los discos a los que se puede mover (con espacio).
	Targets []Volume
	// DockerSparse: el disco de Docker es disperso y lo que se borra en
	// Docker vuelve solo a Windows (sin compactar).
	DockerSparse bool
	// Recycle: capacidad de la Papelera en este disco (0 = desactivada).
	BinCapacity int64
}

// Category devuelve la categoría con ese id (o nil).
func (r *Report) Category(id string) *Category {
	for i := range r.Categories {
		if r.Categories[i].ID == id {
			return &r.Categories[i]
		}
	}
	return nil
}

// TierBytes suma lo que se puede liberar en un nivel (sin contar lo que no
// se puede limpiar ahora).
func (r *Report) TierBytes(t Tier) int64 {
	var n int64
	for i := range r.Categories {
		c := &r.Categories[i]
		if c.Tier == t && c.Blocked == "" {
			n += c.Bytes()
		}
	}
	return n
}

// PlanItem es un elemento que se va a limpiar.
type PlanItem struct {
	Category string
	Title    string // categoría, para el registro
	Item     Item
	Action   Action
	// Recycle: a la Papelera en vez de borrar definitivamente.
	Recycle bool
	// Dest es la unidad de destino al mover ("D:\").
	Dest string
}

// Plan es todo lo que se va a hacer, en orden.
type Plan struct {
	Volume Volume
	Items  []PlanItem
	// Estimate es lo que se esperaba liberar (para el informe).
	Estimate Estimate
}

// StepName agrupa los elementos del plan en pasos para la interfaz.
func StepName(p PlanItem) string {
	switch {
	case p.Item.Op.Kind == OpCommand && p.Item.Op.Command == CmdDockerCompact:
		return "Compactar el disco de Docker"
	case p.Item.Op.Kind == OpCommand && isDockerCommand(p.Item.Op.Command):
		return "Docker"
	case p.Item.Op.Kind == OpCommand && p.Item.Op.Command == CmdComponentCleanup:
		return "Limpieza de componentes de Windows"
	case p.Action == ActMove:
		return "Mover a otro disco"
	case p.Action == ActCompress:
		return "Comprimir"
	case p.Item.Personal:
		return "Archivos personales"
	}
	return p.Title
}

// label es cómo se nombra un elemento del plan en el registro.
func label(pi PlanItem) string {
	if pi.Item.Path != "" {
		return pi.Item.Path
	}
	if pi.Item.Label != "" {
		return pi.Item.Label
	}
	return pi.Title
}

func isDockerCommand(c string) bool {
	switch c {
	case CmdDockerBuildCache, CmdDockerDangling, CmdDockerImage, CmdDockerContainers, CmdDockerVolume, CmdDockerCompact:
		return true
	}
	return false
}

// CleanOptions configura una limpieza.
type CleanOptions struct {
	// Dry: simular (mide y lo cuenta todo, no toca nada).
	Dry bool
	// Log recibe cada línea (ok=false para avisos y errores).
	Log func(ok bool, msg string)
	// Item, si no es nil, se llama al empezar cada elemento del plan (con
	// su índice) y una vez más al terminar (con len(plan.Items)).
	Item func(i int)
}

// Result es lo que ha hecho la limpieza.
type Result struct {
	// Freed es lo que ha bajado de verdad el disco (espacio libre después
	// menos antes); Counted, la suma de lo borrado según cada paso.
	Freed   int64
	Counted int64
	// ToBin es lo que se ha enviado a la Papelera (no libera espacio hasta
	// vaciarla).
	ToBin int64
	Moved int64
	// InDocker es lo borrado dentro de Docker (va incluido en Counted): no
	// se nota en el disco hasta compactar el de Docker, salvo que sea
	// disperso.
	InDocker int64
	Files    int
	Pending  []string // se borrarán al reiniciar
	Skipped  []string // no se tocó (en uso, cambió, no cumple las reglas…)
	Errors   []string
	Steps    []StepResult
}

// StepResult resume un paso.
type StepResult struct {
	Name   string
	Bytes  int64
	Files  int
	Errors int
}
