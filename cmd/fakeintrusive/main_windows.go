//go:build windows

// fakeintrusive es una app intrusiva FALSA para probar AppGuard en una máquina
// virtual. Imita lo que hacen las apps problemáticas:
//
//   - se instala en Program Files, ProgramData y %LOCALAPPDATA%;
//   - crea entrada en "Programas instalados" (opcional), clave Run, tarea
//     programada y un servicio que la relanzan;
//   - mantiene dos procesos "watch" que se relanzan mutuamente;
//   - con --random-names cada relanzamiento usa un exe con nombre distinto;
//   - con --broken-uninstaller su desinstalador no hace nada.
//
// ¡Úsala solo en una VM de pruebas!
package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"appguard/internal/proc"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

const (
	appName   = "FakeIntrusive"
	svcName   = "FakeIntrusiveSvc"
	taskName  = `FakeIntrusive\Updater`
	uninstKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\FakeIntrusive`
	runKey    = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	appKey    = `SOFTWARE\FakeIntrusive`
)

func installDir() string { return filepath.Join(os.Getenv("ProgramFiles"), appName) }
func dataDir() string    { return filepath.Join(os.Getenv("ProgramData"), appName) }
func mainExe() string    { return filepath.Join(installDir(), "fakeintrusive.exe") }

func main() {
	if ok, _ := svc.IsWindowsService(); ok {
		_ = svc.Run(svcName, &service{})
		return
	}
	cmd := "help"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	args := os.Args[2:]
	var err error
	switch cmd {
	case "install":
		err = install(has(args, "--no-uninstall-entry"), has(args, "--random-names"), has(args, "--broken-uninstaller"))
	case "uninstall":
		err = uninstall()
	case "broken-uninstall":
		fmt.Println("(desinstalador roto: no hace nada)")
	case "watch":
		watch()
	case "status":
		status()
	default:
		fmt.Println(`fakeintrusive — app intrusiva de PRUEBA para AppGuard (solo en una VM)

  fakeintrusive install [--no-uninstall-entry] [--random-names] [--broken-uninstaller]
  fakeintrusive uninstall      desinstalador "oficial"
  fakeintrusive status         muestra qué queda instalado o en ejecución`)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func has(args []string, f string) bool {
	for _, a := range args {
		if strings.EqualFold(a, f) {
			return true
		}
	}
	return false
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func randomName() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return "fk_" + hex.EncodeToString(b[:]) + ".exe"
}

func setString(root registry.Key, path, name, val string) error {
	k, _, err := registry.CreateKey(root, path, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, val)
}

func install(noEntry, random, broken bool) error {
	if !winutil.IsElevated() {
		return fmt.Errorf("ejecuta como administrador")
	}
	self, _ := os.Executable()
	fmt.Println("Instalando", appName, "en", installDir())
	if err := copyFile(self, mainExe()); err != nil {
		return err
	}
	if err := copyFile(self, filepath.Join(installDir(), "bin", "fakehelper.exe")); err != nil {
		return err
	}
	_ = os.MkdirAll(dataDir(), 0o755)
	_ = os.WriteFile(filepath.Join(dataDir(), "settings.ini"), []byte("[app]\nintrusive=1\n"), 0o644)
	local := filepath.Join(os.Getenv("LOCALAPPDATA"), appName)
	_ = os.MkdirAll(local, 0o755)
	_ = os.WriteFile(filepath.Join(local, "cache.dat"), []byte("datos de prueba"), 0o644)

	mode := "0"
	if random {
		mode = "1"
	}
	_ = setString(registry.LOCAL_MACHINE, appKey, "Version", "1.0")
	_ = setString(registry.LOCAL_MACHINE, appKey, "RandomNames", mode)
	_ = setString(registry.CURRENT_USER, `Software\`+appName, "Installed", time.Now().Format(time.RFC3339))
	if !noEntry {
		un := `"` + mainExe() + `" uninstall`
		if broken {
			un = `"` + mainExe() + `" broken-uninstall`
		}
		for n, v := range map[string]string{
			"DisplayName": "FakeIntrusive Test App", "Publisher": "AppGuard Test", "DisplayVersion": "1.0",
			"InstallLocation": installDir(), "UninstallString": un, "DisplayIcon": mainExe(),
		} {
			_ = setString(registry.LOCAL_MACHINE, uninstKey, n, v)
		}
	}
	_ = setString(registry.LOCAL_MACHINE, runKey, appName, `"`+mainExe()+`" watch`)
	if out, err := exec.Command("schtasks.exe", "/Create", "/TN", taskName, "/TR", `"`+mainExe()+`" watch`,
		"/SC", "MINUTE", "/MO", "5", "/RU", "SYSTEM", "/F").CombinedOutput(); err != nil {
		fmt.Println("Aviso (tarea):", strings.TrimSpace(string(out)))
	}
	if err := installService(); err != nil {
		fmt.Println("Aviso (servicio):", err)
	}
	spawn()
	spawn()
	fmt.Println("Instalado. Procesos 'watch' en marcha (se relanzan mutuamente).")
	return nil
}

func installService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		s, err = m.CreateService(svcName, mainExe(), mgr.Config{DisplayName: "FakeIntrusive Update Service", StartType: mgr.StartAutomatic})
		if err != nil {
			return err
		}
	}
	defer s.Close()
	_ = s.Start()
	return nil
}

// spawn lanza otro proceso "watch" (con nombre aleatorio si toca).
func spawn() {
	exe := filepath.Join(installDir(), "bin", "fakehelper.exe")
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, appKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		if v, _, _ := k.GetStringValue("RandomNames"); v == "1" {
			n := filepath.Join(installDir(), "bin", randomName())
			if copyFile(mainExe(), n) == nil {
				exe = n
			}
		}
		k.Close()
	}
	if _, err := os.Stat(exe); err != nil {
		exe = mainExe()
	}
	c := exec.Command(exe, "watch")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	_ = c.Start()
}

// watchers devuelve los procesos de la app (menos el propio).
func watchers() []*proc.Proc {
	all, _ := proc.Snapshot()
	self := uint32(os.Getpid())
	var out []*proc.Proc
	for _, p := range all {
		if p.PID != self && wpath.HasPrefix(p.ExePath(), installDir()) {
			out = append(out, p)
		}
	}
	return out
}

// watch se asegura de que siempre haya otro proceso hermano: si lo matan,
// lo relanza en menos de un segundo.
func watch() {
	for {
		if _, err := os.Stat(mainExe()); err != nil {
			time.Sleep(2 * time.Second) // la app ya no está: se queda esperando
			continue
		}
		if len(watchers()) == 0 {
			spawn()
		}
		time.Sleep(700 * time.Millisecond)
	}
}

type service struct{}

func (service) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case c := <-r:
			if c.Cmd == svc.Stop || c.Cmd == svc.Shutdown {
				return false, 0
			}
			if c.Cmd == svc.Interrogate {
				s <- c.CurrentStatus
			}
		case <-tick.C:
			if len(watchers()) == 0 {
				spawn()
			}
		}
	}
}

func uninstall() error {
	fmt.Println("Desinstalando", appName, "(desinstalador oficial)…")
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, appKey)
	if m, err := mgr.Connect(); err == nil {
		if s, err := m.OpenService(svcName); err == nil {
			_, _ = s.Control(svc.Stop)
			_ = s.Delete()
			s.Close()
		}
		m.Disconnect()
	}
	_ = exec.Command("schtasks.exe", "/Delete", "/TN", taskName, "/F").Run()
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, runKey, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		_ = k.DeleteValue(appName)
		k.Close()
	}
	for _, p := range watchers() {
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p.PID); err == nil {
			_ = windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	}
	time.Sleep(500 * time.Millisecond)
	_ = os.RemoveAll(dataDir())
	_ = os.RemoveAll(filepath.Join(installDir(), "bin"))
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, uninstKey)
	// Como muchos desinstaladores reales, deja restos: su propio exe y los
	// datos del usuario.
	fmt.Println("Hecho (quedan restos a propósito).")
	return nil
}

func status() {
	check := func(label string, ok bool) {
		mark := "no"
		if ok {
			mark = "SÍ"
		}
		fmt.Printf("  %-38s %s\n", label, mark)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	keyExists := func(root registry.Key, p string) bool {
		k, err := registry.OpenKey(root, p, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err == nil {
			k.Close()
		}
		return err == nil
	}
	fmt.Println("Estado de FakeIntrusive:")
	check(installDir(), exists(installDir()))
	check(dataDir(), exists(dataDir()))
	check(`%LOCALAPPDATA%\FakeIntrusive`, exists(filepath.Join(os.Getenv("LOCALAPPDATA"), appName)))
	check(`HKLM\`+appKey, keyExists(registry.LOCAL_MACHINE, appKey))
	check("Entrada en Programas instalados", keyExists(registry.LOCAL_MACHINE, uninstKey))
	runOK := false
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, runKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		_, _, e := k.GetStringValue(appName)
		runOK = e == nil
		k.Close()
	}
	check("Inicio automático (Run)", runOK)
	check("Tarea programada", exec.Command("schtasks.exe", "/Query", "/TN", taskName).Run() == nil)
	svcOK := false
	if m, err := mgr.Connect(); err == nil {
		if s, err := m.OpenService(svcName); err == nil {
			svcOK = true
			s.Close()
		}
		m.Disconnect()
	}
	check("Servicio "+svcName, svcOK)
	ws := watchers()
	fmt.Printf("  %-38s %d\n", "Procesos en ejecución", len(ws))
	for _, p := range ws {
		fmt.Printf("      %s (%d)\n", p.Name, p.PID)
	}
}
