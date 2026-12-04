// Package config define la configuración persistente de AppGuard (objetivos a
// vigilar) y el estado. Es código puro, sin dependencias de Windows.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

// SchemaVersion es la versión del formato de config.json.
const SchemaVersion = 1

// Action indica qué hace AppGuard con un objetivo.
type Action string

const (
	// ActionKill solo finaliza los procesos que coincidan (y opcionalmente
	// corta su persistencia y bloquea con IFEO).
	ActionKill Action = "kill"
	// ActionRemove finaliza, desinstala a fondo y bloquea la reinstalación.
	ActionRemove Action = "remove"
	// ActionUninstall desinstala a fondo una sola vez, sin bloquear ni vigilar
	// después. Nunca se guarda en config.json como objetivo vigilado.
	ActionUninstall Action = "uninstall"
)

// Label devuelve una descripción legible de la acción.
func (a Action) Label() string {
	switch a {
	case ActionKill:
		return "Solo finalizar procesos"
	case ActionRemove:
		return "Finalizar + desinstalar a fondo + bloquear"
	case ActionUninstall:
		return "Desinstalación limpia (sin vigilar)"
	}
	return string(a)
}

// Removes indica si la acción desinstala y borra (no solo finaliza).
func (a Action) Removes() bool { return a == ActionRemove || a == ActionUninstall }

// Watches indica si la acción deja la app vigilada por el servicio.
func (a Action) Watches() bool { return a == ActionKill || a == ActionRemove }

// ProcessRule describe qué procesos pertenecen a un objetivo. Un proceso
// coincide si cumple TODOS los campos no vacíos.
type ProcessRule struct {
	// Name: nombre del exe, admite comodines (foo*.exe). Sin comodines es exacto.
	Name string `json:"name,omitempty"`
	// Path: ruta completa con comodines (*\FooApp\*). Sin comodines = carpeta o archivo.
	Path string `json:"path,omitempty"`
	// Company / Product: campos de VersionInfo del exe (subcadena o comodines).
	Company string `json:"company,omitempty"`
	Product string `json:"product,omitempty"`
	// CmdlineContains: texto que debe aparecer en la línea de comandos.
	CmdlineContains string `json:"cmdlineContains,omitempty"`
}

// IsEmpty indica si la regla no tiene ningún criterio.
func (r ProcessRule) IsEmpty() bool {
	return strings.TrimSpace(r.Name) == "" && strings.TrimSpace(r.Path) == "" &&
		strings.TrimSpace(r.Company) == "" && strings.TrimSpace(r.Product) == "" &&
		strings.TrimSpace(r.CmdlineContains) == ""
}

// String describe la regla en una línea.
func (r ProcessRule) String() string {
	var parts []string
	if r.Name != "" {
		parts = append(parts, "nombre="+r.Name)
	}
	if r.Path != "" {
		parts = append(parts, "ruta="+r.Path)
	}
	if r.Company != "" {
		parts = append(parts, "empresa="+r.Company)
	}
	if r.Product != "" {
		parts = append(parts, "producto="+r.Product)
	}
	if r.CmdlineContains != "" {
		parts = append(parts, "cmdline~"+r.CmdlineContains)
	}
	if len(parts) == 0 {
		return "(regla vacía)"
	}
	return strings.Join(parts, " ")
}

// UninstallEntry es una entrada de "Programas instalados" del registro.
type UninstallEntry struct {
	Key                  string `json:"key"` // p.ej. HKLM\SOFTWARE\...\Uninstall\{GUID}
	DisplayName          string `json:"displayName,omitempty"`
	UninstallString      string `json:"uninstallString,omitempty"`
	QuietUninstallString string `json:"quietUninstallString,omitempty"`
	ProductCode          string `json:"productCode,omitempty"`
	WindowsInstaller     bool   `json:"windowsInstaller,omitempty"`
	InstallLocation      string `json:"installLocation,omitempty"`
}

// RunEntry es un valor de arranque automático (Run/RunOnce).
type RunEntry struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// AppxRef identifica un paquete de Microsoft Store / MSIX.
type AppxRef struct {
	Name              string `json:"name"`
	PackageFamilyName string `json:"packageFamilyName,omitempty"`
}

// Target es una aplicación a vigilar.
type Target struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Publisher   string `json:"publisher,omitempty"`
	Enabled     bool   `json:"enabled"`
	Action      Action `json:"action"`

	// MatchDisplayName: patrón (comodines) para reconocer reinstalaciones en
	// "Programas instalados". Vacío = solo por carpeta de instalación.
	MatchDisplayName string `json:"matchDisplayName,omitempty"`

	ProcessRules   []ProcessRule    `json:"processRules,omitempty"`
	Uninstall      []UninstallEntry `json:"uninstall,omitempty"`
	InstallDirs    []string         `json:"installDirs,omitempty"` // admiten %LOCALAPPDATA%, %APPDATA%, %USERPROFILE%
	ExtraPaths     []string         `json:"extraPaths,omitempty"`  // otras carpetas/archivos a borrar
	RegistryKeys   []string         `json:"registryKeys,omitempty"`
	Services       []string         `json:"services,omitempty"`
	ScheduledTasks []string         `json:"scheduledTasks,omitempty"`
	RunEntries     []RunEntry       `json:"runEntries,omitempty"`
	Appx           []AppxRef        `json:"appx,omitempty"`
	IFEONames      []string         `json:"ifeoNames,omitempty"`

	BlockIFEO      bool `json:"blockIFEO"`
	Tombstone      bool `json:"tombstone"`
	CutPersistence bool `json:"cutPersistence"`

	CreatedAt time.Time `json:"createdAt"`
	Notes     string    `json:"notes,omitempty"`
}

// Notifications controla los avisos de escritorio que muestra el agente de
// la bandeja cuando el servicio actúa.
type Notifications struct {
	// Enabled es el interruptor general.
	Enabled bool `json:"enabled"`
	// Kills: avisar cuando se finalizan procesos de una app vigilada.
	Kills bool `json:"kills"`
	// BlockedLaunch: avisar cuando se impide abrir un ejecutable (IFEO).
	BlockedLaunch bool `json:"blockedLaunch"`
	// Removals: avisar cuando se detecta y elimina una reinstalación.
	Removals bool `json:"removals"`
	// LowSpace: avisar cuando a un disco le queda poco espacio (nil = sí,
	// para que las configuraciones anteriores lo tengan activado).
	LowSpace *bool `json:"lowSpace,omitempty"`
}

// WantsLowSpace indica si hay que avisar de poco espacio en disco.
func (n Notifications) WantsLowSpace() bool { return n.LowSpace == nil || *n.LowSpace }

// DefaultNotifications activa todos los avisos.
func DefaultNotifications() Notifications {
	return Notifications{Enabled: true, Kills: true, BlockedLaunch: true, Removals: true}
}

// Config es el contenido de config.json.
type Config struct {
	Version              int            `json:"version"`
	PollIntervalMs       int            `json:"pollIntervalMs"`
	AggressiveIntervalMs int            `json:"aggressiveIntervalMs"`
	AggressiveSeconds    int            `json:"aggressiveSeconds"`
	FullCheckMinutes     int            `json:"fullCheckMinutes"`
	Notifications        *Notifications `json:"notifications,omitempty"`
	Updates              *Updates       `json:"updates,omitempty"`
	// RestorePoint: crear un punto de restauración de Windows antes de
	// desinstalar a fondo desde la interfaz (nil = sí).
	RestorePoint *bool    `json:"restorePoint,omitempty"`
	Targets      []Target `json:"targets"`
}

// WantsRestorePoint indica si hay que crear un punto de restauración antes
// de desinstalar (por defecto, sí).
func (c *Config) WantsRestorePoint() bool {
	return c == nil || c.RestorePoint == nil || *c.RestorePoint
}

// MergeTargets añade a c las apps de src (las importadas de otro equipo):
// las que tienen el mismo id sustituyen a las existentes. Los ajustes de c
// (avisos, actualizaciones...) no cambian.
func (c *Config) MergeTargets(src *Config) (added, replaced int) {
	idx := map[string]int{}
	for i, t := range c.Targets {
		idx[t.ID] = i
	}
	for _, t := range src.Targets {
		if i, ok := idx[t.ID]; ok {
			c.Targets[i] = t
			replaced++
			continue
		}
		idx[t.ID] = len(c.Targets)
		c.Targets = append(c.Targets, t)
		added++
	}
	c.Normalize()
	return added, replaced
}

// Updates controla las actualizaciones automáticas desde GitHub Releases.
type Updates struct {
	// AutoCheck: el servicio busca versiones nuevas periódicamente.
	AutoCheck bool `json:"autoCheck"`
	// AutoInstall: si hay una, la descarga, la verifica y la instala solo.
	AutoInstall bool `json:"autoInstall"`
	// Prerelease: incluir versiones preliminares (marcadas así en GitHub).
	Prerelease bool `json:"prerelease,omitempty"`
}

// DefaultUpdates busca e instala las actualizaciones automáticamente.
func DefaultUpdates() Updates { return Updates{AutoCheck: true, AutoInstall: true} }

// UpdatePrefs devuelve los ajustes de actualización (por defecto, automáticas).
func (c *Config) UpdatePrefs() Updates {
	if c == nil || c.Updates == nil {
		return DefaultUpdates()
	}
	u := *c.Updates
	if !u.AutoCheck {
		u.AutoInstall = false // sin buscar no se puede instalar
	}
	return u
}

// Notify devuelve los ajustes de avisos (por defecto, todos activos).
func (c *Config) Notify() Notifications {
	if c == nil || c.Notifications == nil {
		return DefaultNotifications()
	}
	return *c.Notifications
}

// Default devuelve una configuración vacía con valores por defecto.
func Default() *Config {
	c := &Config{}
	c.Normalize()
	return c
}

// Normalize rellena valores por defecto y limita rangos.
func (c *Config) Normalize() {
	c.Version = SchemaVersion
	c.PollIntervalMs = clamp(c.PollIntervalMs, 1500, 200, 60000)
	c.AggressiveIntervalMs = clamp(c.AggressiveIntervalMs, 200, 50, 5000)
	c.AggressiveSeconds = clamp(c.AggressiveSeconds, 120, 0, 3600)
	c.FullCheckMinutes = clamp(c.FullCheckMinutes, 15, 1, 1440)
	if c.Notifications == nil {
		n := DefaultNotifications()
		c.Notifications = &n
	}
	for i := range c.Targets {
		t := &c.Targets[i]
		if t.Action != ActionKill && t.Action != ActionRemove && t.Action != ActionUninstall {
			t.Action = ActionRemove
		}
		if t.ID == "" {
			t.ID = NewID(t.DisplayName)
		}
		t.IFEONames = dedupeFold(t.IFEONames)
		t.InstallDirs = dedupeFold(t.InstallDirs)
		t.ExtraPaths = dedupeFold(t.ExtraPaths)
		inst := map[string]bool{}
		for _, d := range t.InstallDirs {
			inst[strings.ToLower(d)] = true
		}
		var extra []string
		for _, d := range t.ExtraPaths {
			if !inst[strings.ToLower(d)] {
				extra = append(extra, d)
			}
		}
		t.ExtraPaths = extra
		seenRun := map[string]bool{}
		var runs []RunEntry
		for _, r := range t.RunEntries {
			k := strings.ToLower(r.Key + "|" + r.Name)
			if !seenRun[k] {
				seenRun[k] = true
				runs = append(runs, r)
			}
		}
		t.RunEntries = runs
		seenRule := map[ProcessRule]bool{}
		var rs []ProcessRule
		for _, r := range t.ProcessRules {
			if !r.IsEmpty() && !seenRule[r] {
				seenRule[r] = true
				rs = append(rs, r)
			}
		}
		t.ProcessRules = rs
		t.RegistryKeys = dedupeFold(t.RegistryKeys)
		t.Services = dedupeFold(t.Services)
		t.ScheduledTasks = dedupeFold(t.ScheduledTasks)
	}
}

func clamp(v, def, lo, hi int) int {
	if v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func dedupeFold(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		k := strings.ToLower(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// Find devuelve el objetivo con ese id o nil.
func (c *Config) Find(id string) *Target {
	for i := range c.Targets {
		if c.Targets[i].ID == id {
			return &c.Targets[i]
		}
	}
	return nil
}

// Upsert añade o reemplaza un objetivo (por id).
func (c *Config) Upsert(t Target) {
	if ex := c.Find(t.ID); ex != nil {
		*ex = t
		return
	}
	c.Targets = append(c.Targets, t)
}

// Remove elimina el objetivo con ese id. Devuelve true si existía.
func (c *Config) Remove(id string) bool {
	for i := range c.Targets {
		if c.Targets[i].ID == id {
			c.Targets = append(c.Targets[:i], c.Targets[i+1:]...)
			return true
		}
	}
	return false
}

// Enabled devuelve los objetivos activos y vigilables, ordenados por nombre.
func (c *Config) Enabled() []Target {
	var out []Target
	for _, t := range c.Targets {
		if t.Enabled && t.Action.Watches() {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return out
}

// Clone devuelve una copia profunda.
func (c *Config) Clone() *Config {
	b, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(b, &out)
	return &out
}

// NewID genera un identificador legible y único a partir del nombre.
func NewID(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
		if b.Len() >= 24 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "app"
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	return slug + "-" + hex.EncodeToString(rnd[:])
}

// Load lee la configuración. Si el archivo no existe devuelve la de defecto.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("config.json inválido: %w", err)
	}
	c.Normalize()
	return &c, nil
}

// Save escribe la configuración de forma atómica (archivo temporal + rename).
func Save(path string, c *Config) error {
	c.Normalize()
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, b)
}

// WriteFileAtomic escribe en un temporal y lo renombra sobre el destino.
func WriteFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
