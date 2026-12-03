//go:build windows

// Package setup instala y desinstala AppGuard como aplicación de Windows:
// copia el ejecutable a Program Files, registra el servicio, crea los accesos
// directos, la entrada de "Aplicaciones instaladas" y el inicio automático del
// agente de la bandeja (avisos). También sabe desinstalarse por completo.
package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/proc"
	"appguard/internal/service"
	"appguard/internal/update"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

const (
	uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\AppGuard`
	runKey       = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	runValue     = "AppGuard"
	shortcutName = "AppGuard.lnk"
)

// Options son las opciones de instalación.
type Options struct {
	Version         string
	DesktopShortcut bool
	TrayAtLogon     bool // agente de la bandeja (avisos) al iniciar sesión
	StartTrayNow    bool
}

// DefaultOptions es la instalación recomendada.
func DefaultOptions(version string) Options {
	return Options{Version: version, DesktopShortcut: true, TrayAtLogon: true, StartTrayNow: true}
}

// Info describe la instalación actual.
type Info struct {
	Installed   bool
	Version     string
	Dir         string
	Exe         string
	RunningFrom bool // el proceso actual es el ejecutable instalado
	TrayAtLogon bool
	Desktop     bool
}

// Current devuelve el estado de la instalación.
func Current() Info {
	inf := Info{Dir: config.InstallDir(), Exe: config.InstalledExe()}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		inf.Version, _, _ = k.GetStringValue("DisplayVersion")
		k.Close()
		inf.Installed = winutil.PathExists(inf.Exe)
	}
	if self, err := os.Executable(); err == nil {
		inf.RunningFrom = wpath.Equal(self, inf.Exe)
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, runKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		_, _, err := k.GetStringValue(runValue)
		inf.TrayAtLogon = err == nil
		k.Close()
	}
	inf.Desktop = winutil.PathExists(desktopShortcut())
	return inf
}

func startMenuShortcut() string {
	return wpath.Join(envOr("ProgramData", `C:\ProgramData`), `Microsoft\Windows\Start Menu\Programs`, shortcutName)
}

func desktopShortcut() string {
	return wpath.Join(envOr("PUBLIC", `C:\Users\Public`), "Desktop", shortcutName)
}

func envOr(n, def string) string {
	if v := os.Getenv(n); v != "" {
		return v
	}
	return def
}

func say(out io.Writer, format string, a ...any) {
	if out != nil {
		fmt.Fprintf(out, format+"\n", a...)
	}
}

// Install instala o actualiza AppGuard. Es idempotente: se puede repetir
// para reparar una instalación o actualizarla a otra versión.
func Install(opts Options, out io.Writer) error {
	if !winutil.IsElevated() {
		return errors.New("hace falta ejecutar como administrador")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dst := config.InstalledExe()

	// 1. Cerrar los agentes de la bandeja: bloquean el exe instalado.
	if n := stopTrayAgents(self); n > 0 {
		say(out, "Cerrados %d agentes de la bandeja para actualizar.", n)
	}
	StopOrphanUIs() // copias de la interfaz que se quedaron abiertas sin ventana
	// 2. Copiar el ejecutable (el servicio lo detiene service.Install si hace falta).
	// Si ya había una versión instalada, se guarda una copia para volver a
	// ella si la nueva no consigue arrancar el servicio.
	backup := ""
	if !wpath.Equal(self, dst) {
		if service.IsInstalled() {
			say(out, "Deteniendo el servicio para actualizarlo…")
			_ = service.Stop()
		}
		if _, err := os.Stat(dst); err == nil {
			b := PreviousExe()
			if err := winutil.ReplaceFile(dst, b); err != nil {
				say(out, "Aviso: no se guardó una copia de la versión anterior: %v", err)
			} else {
				backup = b
			}
		}
		say(out, "Copiando AppGuard a %s", config.InstallDir())
		if err := winutil.ReplaceFile(self, dst); err != nil {
			return fmt.Errorf("no se pudo copiar el ejecutable: %w", err)
		}
	}
	// 3. Servicio (desde el exe instalado, para que la ruta sea la definitiva).
	say(out, "Registrando el servicio de vigilancia…")
	err = service.InstallExe(dst, out)
	if err == nil && backup != "" {
		say(out, "Comprobando que el servicio funciona…")
		err = serviceHealthy(healthWait, healthStable)
	}
	if err != nil {
		if backup == "" {
			return fmt.Errorf("servicio: %w", err)
		}
		return rollback(backup, dst, opts.Version, err, out)
	}
	// 4. Accesos directos.
	if err := createShortcut(startMenuShortcut(), dst); err != nil {
		say(out, "Aviso: no se creó el acceso del menú Inicio: %v", err)
	} else {
		say(out, "Acceso directo creado en el menú Inicio.")
	}
	if opts.DesktopShortcut {
		if err := createShortcut(desktopShortcut(), dst); err != nil {
			say(out, "Aviso: no se creó el acceso del escritorio: %v", err)
		} else {
			say(out, "Acceso directo creado en el escritorio.")
		}
	} else {
		_ = os.Remove(desktopShortcut())
	}
	// 5. Entrada en "Aplicaciones instaladas".
	if err := writeUninstallEntry(dst, opts.Version); err != nil {
		return fmt.Errorf("registro de la aplicación: %w", err)
	}
	say(out, "Registrado en \"Aplicaciones instaladas\".")
	// 6. Avisos al iniciar sesión.
	if err := SetTrayAtLogon(opts.TrayAtLogon); err != nil {
		say(out, "Aviso: %v", err)
	}
	if opts.TrayAtLogon && opts.StartTrayNow {
		if err := StartTrayForUser(dst); err != nil {
			say(out, "Aviso: el agente de avisos se iniciará en el próximo inicio de sesión (%v).", err)
		} else {
			say(out, "Agente de avisos iniciado en la bandeja del sistema.")
		}
	}
	say(out, "AppGuard %s instalado.", opts.Version)
	return nil
}

// PreviousExe es la copia de la versión anterior que se guarda al actualizar.
func PreviousExe() string { return wpath.Join(config.UpdatesDir(), "previous", "appguard.exe") }

// Tiempo para que el servicio arranque y tiempo que tiene que seguir en
// marcha (sin caerse y reiniciarse) para dar la actualización por buena.
var (
	healthWait   = 30 * time.Second
	healthStable = 10 * time.Second
)

// serviceHealthy espera a que el servicio esté en ejecución y comprueba que
// sigue así durante stable.
func serviceHealthy(wait, stable time.Duration) error {
	deadline := time.Now().Add(wait)
	for !service.IsRunning() {
		if time.Now().After(deadline) {
			return fmt.Errorf("el servicio no arranca (estado: %s)", service.Status())
		}
		time.Sleep(500 * time.Millisecond)
	}
	until := time.Now().Add(stable)
	for time.Now().Before(until) {
		time.Sleep(500 * time.Millisecond)
		if st := service.Status(); st != "en ejecución" {
			return fmt.Errorf("el servicio se ha detenido nada más arrancar (estado: %s)", st)
		}
	}
	return nil
}

// rollback vuelve a la versión anterior cuando la nueva no funciona y anota
// la versión como fallida para que no se reintente sola.
func rollback(backup, dst, version string, cause error, out io.Writer) error {
	say(out, "La versión %s no funciona: %v", version, cause)
	say(out, "Volviendo a la versión anterior…")
	_ = service.Stop()
	if err := winutil.ReplaceFile(backup, dst); err != nil {
		return fmt.Errorf("%v; y no se pudo restaurar la versión anterior: %w", cause, err)
	}
	if err := service.InstallExe(dst, out); err != nil {
		return fmt.Errorf("%v; se restauró la versión anterior pero su servicio no arranca: %w", cause, err)
	}
	path := config.UpdateStatusPath()
	st := update.LoadStatus(path)
	st.Pending, st.Failed = "", strings.TrimPrefix(version, "v")
	_ = update.SaveStatus(path, st)
	return fmt.Errorf("la versión %s no arrancaba el servicio y se ha vuelto a la anterior: %v", version, cause)
}

// CleanupOldCopies borra restos de actualizaciones anteriores (.old-*).
func CleanupOldCopies() {
	ents, err := os.ReadDir(config.InstallDir())
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.Contains(strings.ToLower(e.Name()), ".exe.old-") || strings.HasSuffix(strings.ToLower(e.Name()), ".exe.new") {
			_ = os.Remove(wpath.Join(config.InstallDir(), e.Name()))
		}
	}
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func createShortcut(lnk, target string) error {
	script := fmt.Sprintf(`$s=(New-Object -ComObject WScript.Shell).CreateShortcut(%s);`+
		`$s.TargetPath=%s;$s.WorkingDirectory=%s;$s.IconLocation=%s;$s.Description=%s;$s.Save()`,
		psQuote(lnk), psQuote(target), psQuote(wpath.Dir(target)), psQuote(target+",0"), psQuote(brand.Tagline))
	if err := os.MkdirAll(wpath.Dir(lnk), 0o755); err != nil {
		return err
	}
	_, err := winutil.PowerShell(60*time.Second, script)
	return err
}

func writeUninstallEntry(exe, version string) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstallKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	q := `"` + exe + `"`
	sz := uint32(0)
	if st, err := os.Stat(exe); err == nil {
		sz = uint32(st.Size() / 1024)
	}
	for n, v := range map[string]string{
		"DisplayName":          brand.Name,
		"DisplayVersion":       version,
		"Publisher":            brand.Name,
		"DisplayIcon":          exe + ",0",
		"InstallLocation":      config.InstallDir(),
		"UninstallString":      q + " uninstall-app",
		"QuietUninstallString": q + " uninstall-app --quiet",
		"Comments":             brand.Tagline,
		"InstallDate":          time.Now().Format("20060102"),
	} {
		if err := k.SetStringValue(n, v); err != nil {
			return err
		}
	}
	for n, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": sz} {
		if err := k.SetDWordValue(n, v); err != nil {
			return err
		}
	}
	return nil
}

// SetTrayAtLogon activa o desactiva el agente de avisos al iniciar sesión
// (para todos los usuarios).
func SetTrayAtLogon(on bool) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, runKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runValue); err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return err
		}
		return nil
	}
	return k.SetStringValue(runValue, `"`+config.InstalledExe()+`" tray`)
}

// stopTrayAgents cierra los "appguard.exe tray" (de cualquier sesión) salvo
// el proceso actual. Devuelve cuántos cerró.
func stopTrayAgents(self string) int {
	all, err := proc.Snapshot()
	if err != nil {
		return 0
	}
	me := uint32(os.Getpid())
	n := 0
	for _, p := range all {
		if p.PID == me || !strings.EqualFold(p.Name, config.ExeName) {
			continue
		}
		if !strings.Contains(strings.ToLower(p.Cmdline()), " tray") {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, p.PID)
		if err != nil {
			continue
		}
		if windows.TerminateProcess(h, 0) == nil {
			_, _ = windows.WaitForSingleObject(h, 3000)
			n++
		}
		windows.CloseHandle(h)
	}
	return n
}

// StopTrayAgents cierra todos los agentes de la bandeja.
func StopTrayAgents() int { self, _ := os.Executable(); return stopTrayAgents(self) }

var (
	advapi32                    = windows.NewLazySystemDLL("advapi32.dll")
	procCreateProcessWithTokenW = advapi32.NewProc("CreateProcessWithTokenW")
	errNoShell                  = errors.New("no se encontró el Explorador de la sesión")
)

// StartTrayForUser lanza el agente de la bandeja SIN privilegios, con el
// token del Explorador de cada usuario (desde un proceso elevado, un
// lanzamiento normal heredaría la elevación). Se lanza en todas las sesiones
// con escritorio: la actualización automática la hace el servicio desde la
// sesión 0, que no tiene Explorador, y antes cierra los agentes de todas las
// sesiones. Si un usuario ya tiene el agente abierto, el nuevo se cierra solo.
func StartTrayForUser(exe string) error {
	if !winutil.IsElevated() {
		return exec.Command(exe, "tray").Start()
	}
	shells, err := shellsBySession()
	if err != nil {
		return err
	}
	if len(shells) == 0 {
		return errNoShell
	}
	var firstErr error
	started := 0
	for _, pid := range shells {
		h, err := startWithShellToken(pid, exe, "tray")
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		windows.CloseHandle(h)
		started++
	}
	if started == 0 {
		return firstErr
	}
	return nil
}

// shellsBySession devuelve un Explorador por cada sesión de usuario (la 0 es
// la de los servicios y nunca tiene escritorio).
func shellsBySession() (map[uint32]uint32, error) {
	all, err := proc.Snapshot()
	if err != nil {
		return nil, err
	}
	out := map[uint32]uint32{}
	for _, p := range all {
		if !strings.EqualFold(p.Name, "explorer.exe") {
			continue
		}
		var s uint32
		if windows.ProcessIdToSessionId(p.PID, &s) == nil && s != 0 {
			if _, ok := out[s]; !ok {
				out[s] = p.PID
			}
		}
	}
	return out, nil
}

// RunAsShellUser ejecuta "exe args" como el usuario de la sesión, sin
// elevación, espera a que termine y devuelve su código de salida.
func RunAsShellUser(exe, args string, timeout time.Duration) (int, error) {
	var h windows.Handle
	if !winutil.IsElevated() {
		c := exec.Command(exe, strings.Fields(args)...)
		if err := c.Start(); err != nil {
			return -1, err
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		select {
		case <-done:
			return c.ProcessState.ExitCode(), nil
		case <-time.After(timeout):
			_ = c.Process.Kill()
			return -1, errors.New("no terminó a tiempo")
		}
	}
	h, err := startAsShellUser(exe, args)
	if err != nil {
		return -1, err
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return -1, err
	}
	if ev != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(h, 1)
		return -1, errors.New("no terminó a tiempo")
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return -1, err
	}
	return int(code), nil
}

// startAsShellUser lanza "exe args" con el token del Explorador de esta
// sesión y devuelve el identificador del proceso.
func startAsShellUser(exe, args string) (windows.Handle, error) {
	var mySession uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &mySession); err != nil {
		return 0, err
	}
	all, err := proc.Snapshot()
	if err != nil {
		return 0, err
	}
	var shell uint32
	for _, p := range all {
		if !strings.EqualFold(p.Name, "explorer.exe") {
			continue
		}
		var s uint32
		if windows.ProcessIdToSessionId(p.PID, &s) == nil && s == mySession {
			shell = p.PID
			break
		}
	}
	if shell == 0 {
		return 0, errNoShell
	}
	return startWithShellToken(shell, exe, args)
}

// startWithShellToken lanza "exe args" con el token del Explorador shell, en
// su sesión y su escritorio.
func startWithShellToken(shell uint32, exe, args string) (windows.Handle, error) {
	hp, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, shell)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(hp)
	var tok windows.Token
	if err := windows.OpenProcessToken(hp, windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY, &tok); err != nil {
		return 0, err
	}
	defer tok.Close()
	var dup windows.Token
	if err := windows.DuplicateTokenEx(tok, windows.TOKEN_ALL_ACCESS, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dup); err != nil {
		return 0, err
	}
	defer dup.Close()
	_ = winutil.EnablePrivileges("SeImpersonatePrivilege")
	app, _ := syscall.UTF16PtrFromString(exe)
	cmd, _ := syscall.UTF16PtrFromString(`"` + exe + `" ` + args)
	dir, _ := syscall.UTF16PtrFromString(wpath.Dir(exe))
	desk, _ := syscall.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	r, _, err := procCreateProcessWithTokenW.Call(uintptr(dup), 0,
		uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(cmd)), 0, 0,
		uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r == 0 {
		// CreateProcessWithTokenW depende del servicio "Inicio de sesión
		// secundario"; el servicio de AppGuard (LocalSystem) puede usar
		// CreateProcessAsUser en su lugar.
		_ = winutil.EnablePrivileges("SeAssignPrimaryTokenPrivilege", "SeIncreaseQuotaPrivilege")
		if e2 := windows.CreateProcessAsUser(dup, app, cmd, nil, nil, false, 0, nil, dir, &si, &pi); e2 != nil {
			return 0, fmt.Errorf("CreateProcessWithTokenW: %w; CreateProcessAsUser: %v", err, e2)
		}
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

// ---------------------------------------------------------------------------
// Desinstalación de AppGuard

// UninstallOptions controla la desinstalación de AppGuard.
type UninstallOptions struct {
	KeepData bool // conservar config.json y registros
}

// Uninstall quita AppGuard del equipo: bloqueos, servicio, agentes, accesos
// directos, entrada de "Aplicaciones instaladas" y archivos. unblockAll se
// inyecta (vive en internal/app) para evitar un ciclo de paquetes.
func Uninstall(opts UninstallOptions, unblockAll func(io.Writer) error, out io.Writer) error {
	if !winutil.IsElevated() {
		return errors.New("hace falta ejecutar como administrador")
	}
	say(out, "Quitando los bloqueos (IFEO, carpetas bloqueadas)…")
	if unblockAll != nil {
		if err := unblockAll(out); err != nil {
			say(out, "Aviso: %v", err)
		}
	}
	if n := StopTrayAgents(); n > 0 {
		say(out, "Cerrados %d agentes de la bandeja.", n)
	}
	if err := SetTrayAtLogon(false); err != nil {
		say(out, "Aviso: %v", err)
	}
	if err := service.Uninstall(out, !opts.KeepData); err != nil {
		say(out, "Aviso: %v", err)
	}
	for _, l := range []string{startMenuShortcut(), desktopShortcut()} {
		if err := os.Remove(l); err == nil {
			say(out, "Borrado %s", l)
		}
	}
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, uninstallKey); err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		say(out, "Aviso: no se borró la entrada de Aplicaciones instaladas: %v", err)
	}
	_ = os.Remove(wpath.Join(envOr("LOCALAPPDATA", ""), "AppGuard", "tray.log"))
	removeInstallDirLater()
	say(out, "AppGuard se ha desinstalado.")
	return nil
}

// removeInstallDirLater borra la carpeta de instalación cuando termine este
// proceso (no puede borrarse a sí mismo mientras se ejecuta). Si falla, queda
// programado para el próximo reinicio.
func removeInstallDirLater() {
	dir := config.InstallDir()
	self, _ := os.Executable()
	if !wpath.HasPrefix(self, dir) {
		_, _ = winutil.ForceRemoveAll(dir)
		return
	}
	_ = winutil.DeleteOnReboot(config.InstalledExe())
	_ = winutil.DeleteOnReboot(dir)
	// Reintenta cada segundo durante 10 minutos: la interfaz puede seguir
	// abierta mostrando el resultado hasta que el usuario la cierre.
	script := fmt.Sprintf(`/c for /l %%i in (1,1,600) do @if exist "%[1]s" (rd /s /q "%[1]s" 2>nul & ping -n 2 127.0.0.1 >nul)`, dir)
	c := exec.Command(winutil.System32("cmd.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `cmd.exe ` + script,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	c.Dir = envOr("SystemRoot", `C:\Windows`)
	_ = c.Start()
}
