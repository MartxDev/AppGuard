//go:build windows

// Package persist localiza y neutraliza los mecanismos con los que una app se
// vuelve a abrir: servicios, tareas programadas y entradas Run/RunOnce.
package persist

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"appguard/internal/config"
	"appguard/internal/uninstall"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// ---------------------------------------------------------------------------
// Servicios

// Service describe un servicio o driver registrado.
type Service struct {
	Name        string
	DisplayName string
	ImagePath   string // tal cual en el registro
	File        string // ejecutable resuelto
	Start       uint64
	Type        uint64
}

// IsDriver indica si es un driver de kernel o de sistema de archivos.
func (s Service) IsDriver() bool { return s.Type == 1 || s.Type == 2 }

const servicesKey = `SYSTEM\CurrentControlSet\Services`

// ListServices lee todos los servicios del registro (rápido, sin abrir el SCM).
func ListServices() []Service {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	out := make([]Service, 0, len(names))
	for _, n := range names {
		sk, err := registry.OpenKey(k, n, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		img := winutil.ReadString(sk, "ImagePath")
		if img == "" {
			sk.Close()
			continue
		}
		s := Service{
			Name:        n,
			DisplayName: winutil.ReadString(sk, "DisplayName"),
			ImagePath:   img,
			Start:       winutil.ReadDWORD(sk, "Start"),
			Type:        winutil.ReadDWORD(sk, "Type"),
		}
		sk.Close()
		s.File = ResolveImagePath(img)
		out = append(out, s)
	}
	return out
}

// ResolveImagePath convierte un ImagePath en la ruta del ejecutable.
func ResolveImagePath(img string) string {
	img = winutil.ExpandEnv(strings.TrimSpace(img))
	sysroot := os.Getenv("SystemRoot")
	low := strings.ToLower(img)
	switch {
	case strings.HasPrefix(low, `\systemroot\`):
		img = sysroot + img[len(`\systemroot`):]
	case strings.HasPrefix(low, `\??\`):
		img = img[4:]
	case strings.HasPrefix(low, `system32\`):
		img = wpath.Join(sysroot, img)
	}
	exe, _ := uninstall.SplitCommandLine(img)
	return wpath.Norm(exe)
}

// StopAndDisable detiene el servicio y lo deshabilita.
func StopAndDisable(name string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return err
	}
	defer s.Close()
	if cfg, err := s.Config(); err == nil && cfg.StartType != mgr.StartDisabled {
		cfg.StartType = mgr.StartDisabled
		cfg.DelayedAutoStart = false
		_ = s.UpdateConfig(cfg)
	}
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if _, err := s.Control(svc.Stop); err != nil && st.State != svc.StopPending {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		st, err = s.Query()
		if err != nil || st.State == svc.Stopped {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("el servicio no se detuvo a tiempo (se finalizará su proceso)")
}

// ServicePID devuelve el PID del proceso del servicio (0 si no está activo).
func ServicePID(name string) uint32 {
	m, err := mgr.Connect()
	if err != nil {
		return 0
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return 0
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return 0
	}
	return st.ProcessId
}

// DeleteService marca el servicio para borrarse. Si es un driver, también
// programa el borrado de su archivo al reiniciar.
func DeleteService(sv Service) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(sv.Name)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return err
	}
	err = s.Delete()
	s.Close()
	if err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return err
	}
	if sv.IsDriver() && sv.File != "" && strings.EqualFold(wpath.Ext(sv.File), ".sys") {
		_ = winutil.DeleteOnReboot(sv.File)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Tareas programadas

// Task es una tarea programada leída de C:\Windows\System32\Tasks.
type Task struct {
	Path     string   // \Carpeta\Nombre
	File     string   // archivo XML
	Commands []string // "exe args" de cada acción Exec
	Enabled  bool
}

type taskXML struct {
	Settings struct {
		Enabled string `xml:"Enabled"`
	} `xml:"Settings"`
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

func decodeTaskFile(b []byte) []byte {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE { // UTF-16 LE con BOM
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return []byte(string(utf16.Decode(u)))
	}
	return bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

// TasksDir es la carpeta donde Windows guarda las tareas.
func TasksDir() string { return winutil.System32("Tasks") }

// ListTasks lee todas las tareas (formato XML, independiente del idioma).
func ListTasks() []Task {
	root := TasksDir()
	var out []Task
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		var tx taskXML
		dec := xml.NewDecoder(bytes.NewReader(decodeTaskFile(b)))
		dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
		if dec.Decode(&tx) != nil {
			return nil
		}
		rel, _ := wpath.Rel(p, root)
		t := Task{Path: `\` + rel, File: p, Enabled: !strings.EqualFold(strings.TrimSpace(tx.Settings.Enabled), "false")}
		for _, e := range tx.Actions.Exec {
			t.Commands = append(t.Commands, strings.TrimSpace(winutil.ExpandEnv(e.Command)+" "+e.Arguments))
		}
		out = append(out, t)
		return nil
	})
	return out
}

// DisableTask deshabilita una tarea.
func DisableTask(path string) error {
	_, err := winutil.Run(30*time.Second, winutil.System32("schtasks.exe"), "/Change", "/TN", path, "/DISABLE")
	return err
}

// DeleteTask borra una tarea. Si schtasks falla (tarea dañada o protegida),
// borra el XML y sus entradas en TaskCache.
func DeleteTask(t Task) error {
	_, err := winutil.Run(30*time.Second, winutil.System32("schtasks.exe"), "/Delete", "/TN", t.Path, "/F")
	if err == nil {
		return nil
	}
	if t.File != "" {
		if _, ferr := winutil.ForceRemoveAll(t.File); ferr != nil {
			return err
		}
	}
	treeKey := `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\Tree` + t.Path
	if h, oerr := winutil.OpenRead(treeKey); oerr == nil {
		id := winutil.ReadString(h, "Id")
		h.Close()
		if id != "" {
			for _, sub := range []string{"Tasks", "Plain", "Logon", "Boot", "Maintenance"} {
				_ = winutil.DeleteKeyTree(`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\` + sub + `\` + id)
			}
		}
	}
	return winutil.DeleteKeyTree(treeKey)
}

// ---------------------------------------------------------------------------
// Entradas Run/RunOnce

var runSubkeys = []string{
	`SOFTWARE\Microsoft\Windows\CurrentVersion\Run`,
	`SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce`,
	`SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\Explorer\Run`,
	`SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`,
	`SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\RunOnce`,
}

// RunKeys devuelve todas las claves Run de la máquina y de los usuarios
// con sesión cargada.
func RunKeys() []string {
	var out []string
	for _, s := range runSubkeys {
		out = append(out, `HKLM\`+s)
	}
	for _, sid := range winutil.LoadedUserSIDs() {
		for _, s := range runSubkeys[:3] {
			out = append(out, `HKU\`+sid+`\`+s)
		}
	}
	return out
}

// ListRunEntries lee todas las entradas de arranque automático.
func ListRunEntries() []config.RunEntry {
	var out []config.RunEntry
	for _, k := range RunKeys() {
		for name, val := range winutil.Values(k) {
			out = append(out, config.RunEntry{Key: k, Name: name, Value: val})
		}
	}
	return out
}

// DeleteRunEntry borra la entrada y su marca en StartupApproved.
func DeleteRunEntry(e config.RunEntry) error {
	err := winutil.DeleteValue(e.Key, e.Name)
	i := strings.Index(strings.ToUpper(e.Key), `\SOFTWARE\`)
	if i < 0 {
		return err
	}
	root := e.Key[:i]
	for _, sub := range []string{"Run", "Run32"} {
		_ = winutil.DeleteValue(root+`\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\`+sub, e.Name)
	}
	return err
}

// References indica si un texto (comando, ImagePath...) apunta a alguna de
// las carpetas o ejecutables indicados.
func References(text string, dirs, exeNames []string) bool {
	if text == "" {
		return false
	}
	low := strings.ToLower(strings.ReplaceAll(text, "/", `\`))
	for _, d := range dirs {
		d = strings.ToLower(wpath.Norm(d))
		if len(d) >= 6 && strings.Contains(low, d) {
			return true
		}
	}
	exe, _ := uninstall.SplitCommandLine(text)
	base := strings.ToLower(wpath.Base(exe))
	for _, n := range exeNames {
		if base != "" && strings.EqualFold(base, n) {
			return true
		}
	}
	return false
}
