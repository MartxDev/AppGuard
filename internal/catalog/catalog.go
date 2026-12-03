// Package catalog es una lista de apps intrusivas conocidas (adware, falsos
// optimizadores y navegadores que se instalan de rebote) con lo necesario
// para reconocerlas: su nombre en "Programas instalados" y reglas de
// procesos. Sirve para bloquearlas con un clic; la revisión de siempre se
// sigue mostrando antes de actuar.
package catalog

import (
	"path/filepath"
	"strings"

	"appguard/internal/config"
	"appguard/internal/inventory"
	"appguard/internal/rules"
)

// Entry es una app conocida.
type Entry struct {
	ID        string
	Name      string
	Publisher string
	// Why explica por qué se considera intrusiva.
	Why string
	// DisplayNames: patrones (comodines) de su nombre en Programas instalados.
	DisplayNames []string
	// Rules reconocen sus procesos (por carpeta, sobre todo).
	Rules []config.ProcessRule
}

// Entries es el catálogo, ordenado por nombre.
var Entries = []Entry{
	{ID: "bytefence", Name: "ByteFence Anti-Malware", Publisher: "Byte Technologies",
		Why:          "Antimalware que suele llegar empaquetado con otros instaladores y cambia el buscador del navegador.",
		DisplayNames: []string{"ByteFence*"},
		Rules:        []config.ProcessRule{{Path: `*\ByteFence\*`}}},
	{ID: "driver-support", Name: "Driver Support",
		Why:          "Actualizador de controladores de pago que se instala de rebote y muestra avisos alarmistas.",
		DisplayNames: []string{"Driver Support*"},
		Rules:        []config.ProcessRule{{Path: `*\Driver Support\*`}}},
	{ID: "mcafee-webadvisor", Name: "McAfee WebAdvisor", Publisher: "McAfee",
		Why:          "Extensión y servicio que vienen marcados por defecto en instaladores de terceros (Adobe, Java...).",
		DisplayNames: []string{"McAfee WebAdvisor*"},
		Rules:        []config.ProcessRule{{Path: `*\McAfee\WebAdvisor\*`}}},
	{ID: "mypc-backup", Name: "MyPC Backup", Publisher: "JDi Backup",
		Why:          "Copia de seguridad en la nube que se instala empaquetada y muestra avisos insistentes para pagar.",
		DisplayNames: []string{"MyPC Backup*"},
		Rules:        []config.ProcessRule{{Path: `*\MyPC Backup\*`}}},
	{ID: "onelaunch", Name: "OneLaunch", Publisher: "OneLaunch Technologies",
		Why:          "Barra y navegador que se instalan sin dejarlo claro, se abren al iniciar sesión y cambian el buscador.",
		DisplayNames: []string{"OneLaunch*"},
		Rules:        []config.ProcessRule{{Path: `*\OneLaunch\*`}}},
	{ID: "pc-accelerate", Name: "PC Accelerate", Publisher: "Speedchecker",
		Why:          "Falso optimizador que exagera problemas para vender una licencia.",
		DisplayNames: []string{"PC Accelerate*"},
		Rules:        []config.ProcessRule{{Path: `*\PC Accelerate*\*`}}},
	{ID: "pc-app-store", Name: "PC App Store",
		Why:          "Tienda de aplicaciones que llega empaquetada, se inicia con Windows y muestra anuncios.",
		DisplayNames: []string{"PC App Store*"},
		Rules:        []config.ProcessRule{{Path: `*\PC App Store\*`}}},
	{ID: "reimage", Name: "Reimage Repair", Publisher: "Reimage",
		Why:          "Falso reparador: «encuentra» problemas en el análisis gratuito para cobrar por arreglarlos.",
		DisplayNames: []string{"Reimage Repair*"},
		Rules:        []config.ProcessRule{{Path: `*\Reimage Repair\*`}}},
	{ID: "restoro", Name: "Restoro", Publisher: "Restoro",
		Why:          "Falso reparador, sucesor de Reimage, con el mismo modelo de avisos alarmistas.",
		DisplayNames: []string{"Restoro*"},
		Rules:        []config.ProcessRule{{Path: `*\Restoro\*`}}},
	{ID: "santivirus", Name: "SAntivirus (Segurazo)", Publisher: "Digital Communications",
		Why:          "Antivirus falso que se instala empaquetado, es difícil de desinstalar y se reinstala solo.",
		DisplayNames: []string{"SAntivirus*", "Segurazo*"},
		Rules:        []config.ProcessRule{{Path: `*\SAntivirus\*`}, {Path: `*\Segurazo\*`}}},
	{ID: "search-protect", Name: "Search Protect (Conduit)", Publisher: "Conduit",
		Why:          "Secuestrador del navegador: fija su buscador y su página de inicio y los restaura si los cambias.",
		DisplayNames: []string{"Search Protect*"},
		Rules:        []config.ProcessRule{{Path: `*\SearchProtect\*`}}},
	{ID: "wajam", Name: "Wajam", Publisher: "Wajam",
		Why:          "Adware que inyecta anuncios en las páginas y se esconde con nombres aleatorios.",
		DisplayNames: []string{"Wajam*"},
		Rules:        []config.ProcessRule{{Path: `*\Wajam\*`}}},
	{ID: "wave-browser", Name: "Wave Browser", Publisher: "Wavesor Software",
		Why:          "Navegador que se instala sin pedirlo, se pone como predeterminado y se reinstala con tareas programadas.",
		DisplayNames: []string{"Wave Browser*"},
		Rules:        []config.ProcessRule{{Path: `*\WaveBrowser\*`}, {Name: "wavebrowser.exe"}}},
	{ID: "webdiscover", Name: "WebDiscover Browser", Publisher: "WebDiscover",
		Why:          "Navegador y barra de búsqueda que cambian el buscador y se inician con Windows.",
		DisplayNames: []string{"WebDiscover*"},
		Rules:        []config.ProcessRule{{Path: `*\WebDiscoverBrowser\*`}}},
}

// Match es lo que se ha encontrado de una entrada en el equipo.
type Match struct {
	Programs []inventory.Program
	Procs    int // procesos en ejecución
}

// Found indica si la app está en el equipo.
func (m Match) Found() bool { return len(m.Programs) > 0 || m.Procs > 0 }

// Detect busca cada entrada entre los programas instalados y los procesos.
func Detect(progs []inventory.Program, groups []inventory.ProcGroup) map[string]Match {
	out := map[string]Match{}
	for _, e := range Entries {
		var m Match
		for _, p := range progs {
			if e.MatchesProgram(p.DisplayName) {
				m.Programs = append(m.Programs, p)
			}
		}
		for _, g := range groups {
			if rules.MatchAny(e.Rules, groupView{g}) {
				m.Procs += g.Count()
			}
		}
		if m.Found() {
			out[e.ID] = m
		}
	}
	return out
}

// MatchesProgram indica si name es el de la entrada en Programas instalados.
func (e Entry) MatchesProgram(name string) bool {
	for _, pat := range e.DisplayNames {
		if rules.Glob(pat, strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// Apply completa un objetivo propuesto con lo que sabe el catálogo: sus
// reglas de procesos y el patrón para reconocer reinstalaciones.
func (e Entry) Apply(t *config.Target) {
	t.ProcessRules = append(t.ProcessRules, e.Rules...)
	if t.MatchDisplayName == "" && len(e.DisplayNames) > 0 {
		t.MatchDisplayName = e.DisplayNames[0]
	}
	if t.DisplayName == "" {
		t.DisplayName = e.Name
	}
	if t.Notes == "" {
		t.Notes = "Del catálogo de apps intrusivas: " + e.Why
	}
}

// groupView adapta un grupo de procesos al comparador de reglas.
type groupView struct{ g inventory.ProcGroup }

func (v groupView) ExeName() string {
	if v.g.Name != "" {
		return v.g.Name
	}
	return filepath.Base(v.g.Path)
}
func (v groupView) ExePath() string { return v.g.Path }
func (v groupView) Company() string { return v.g.Company }
func (v groupView) Product() string { return v.g.Product }
func (v groupView) Cmdline() string { return v.g.Cmdline }
