//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/app"
	"appguard/internal/brand"
	"appguard/internal/config"
	"appguard/internal/core"
	"appguard/internal/gui"
	"appguard/internal/setup"
	"appguard/internal/update"
)

// El ejecutable se compila como aplicación de ventanas (-H windowsgui) para
// que la interfaz, la bandeja y el bloqueo IFEO no abran una consola. Los
// comandos de texto se enganchan a la consola desde la que se lanzaron, o
// abren una propia.

var (
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procAllocConsole  = kernel32.NewProc("AllocConsole")
	procMessageBox    = user32.NewProc("MessageBoxW")
)

const attachParentProcess = ^uintptr(0) // (DWORD)-1

// consoleCmd indica si el comando escribe en consola.
func consoleCmd(cmd string, args []string) bool {
	switch cmd {
	case "tray", "blocked":
		return false
	case "ui":
		return false
	case "uninstall-app", "setup":
		return hasFlag(args, "--quiet", "/quiet", "-q")
	}
	return true
}

func stdValid(f *os.File) bool {
	if f == nil {
		return false
	}
	h := windows.Handle(f.Fd())
	if h == 0 || h == windows.InvalidHandle {
		return false
	}
	t, err := windows.GetFileType(h)
	return err == nil && t != windows.FILE_TYPE_UNKNOWN
}

// ensureConsole prepara stdin/stdout/stderr. Devuelve true si ha creado una
// consola nueva (y entonces conviene esperar a Enter antes de cerrarla).
func ensureConsole(forceNew bool) bool {
	if h, _, _ := procGetConsoleWn.Call(); h != 0 {
		return false // compilado como aplicación de consola o ya enganchado
	}
	if !forceNew && stdValid(os.Stdout) {
		return false // salida redirigida a un archivo o tubería
	}
	created := false
	if forceNew {
		r, _, _ := procAllocConsole.Call()
		created = r != 0
	} else if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		r, _, _ := procAllocConsole.Call()
		created = r != 0
	}
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = out, out
		_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(out.Fd()))
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(out.Fd()))
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
		os.Stdin = in
		_ = windows.SetStdHandle(windows.STD_INPUT_HANDLE, windows.Handle(in.Fd()))
	}
	if !created {
		fmt.Println() // la consola del padre ya mostró el prompt
	}
	return created
}

// attachConsole engancha la consola para help y version.
func attachConsole() { ensureConsole(false) }

// messageBox muestra un error cuando no hay consola donde escribirlo.
func messageBox(text string, isErr bool) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(brand.Name)
	flags := uintptr(0x40) // MB_ICONINFORMATION
	if isErr {
		flags = 0x10 // MB_ICONERROR
	}
	_, _, _ = procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags)
}

func flagValue(args []string, name string) string {
	for i, a := range args {
		if strings.EqualFold(a, name) && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v
		}
	}
	return ""
}

// ui abre la interfaz gráfica.
func ui(args []string) int {
	demo := hasFlag(args, "--demo")
	var b core.Backend = app.Backend{}
	if demo {
		b = core.NewDemo()
	}
	opts := gui.Options{Backend: b, Version: version, Page: flagValue(args, "--page")}
	if !demo {
		setup.CleanupOldCopies()
		go setup.StopOrphanUIs()
		opts.Setup = setupAdapter{}
		opts.Updater = updaterAdapter{}
	}
	opts.ConfirmUninstall = hasFlag(args, "--uninstall")
	opts.OnError = func(err error) {
		logCrash(err)
		messageBox("La interfaz se cerró por un error:\n\n"+firstLine(err.Error()), true)
	}
	// Run termina el proceso al cerrar la ventana.
	if err := gui.Run(opts); err != nil {
		opts.OnError(err)
		return 1
	}
	return 0
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func logCrash(err error) {
	p := config.LogDir() + `\ui-crash.log`
	if f, e := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); e == nil {
		fmt.Fprintf(f, "%s\r\n\r\n", err)
		f.Close()
	}
}

// setupCmd instala AppGuard sin interfaz (--quiet) o abre el asistente.
func setupCmd(args []string) int {
	if !hasFlag(args, "--quiet", "/quiet", "-q") {
		return ui(append(args, "--fresh"))
	}
	opts := setup.DefaultOptions(version)
	opts.DesktopShortcut = !hasFlag(args, "--no-desktop")
	opts.TrayAtLogon = !hasFlag(args, "--no-tray")
	if hasFlag(args, "--update") {
		// Actualización: se conservan las opciones de la instalación actual.
		if cur := setup.Current(); cur.Installed {
			opts.DesktopShortcut, opts.TrayAtLogon = cur.Desktop, cur.TrayAtLogon
		}
	}
	opts.StartTrayNow = opts.TrayAtLogon
	if err := setup.Install(opts, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

// updaterAdapter conecta la interfaz con internal/update.
type updaterAdapter struct{}

func (updaterAdapter) Repo() string { return update.Repo }

func (updaterAdapter) Status() update.Status { return update.LoadStatus(config.UpdateStatusPath()) }

func (updaterAdapter) Check(prerelease bool) (update.Status, error) {
	c := update.NewClient()
	c.Prerelease = prerelease
	st, _, err := c.Check(context.Background(), config.UpdateStatusPath())
	return st, err
}

func (updaterAdapter) Install(prerelease bool, progress func(done, total int64), out io.Writer) error {
	ctx := context.Background()
	c := update.NewClient()
	c.Prerelease = prerelease
	st, rel, err := c.Check(ctx, config.UpdateStatusPath())
	if err != nil {
		return err
	}
	if !st.Available {
		return fmt.Errorf("ya tienes la última versión (%s)", st.Latest)
	}
	exe, err := update.Prepare(ctx, c, rel, progress)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Versión %s descargada y verificada (SHA-256 correcto).\n", st.Latest)
	update.MarkPending(st.Latest)
	return update.Install(exe, out)
}

// updateCmd busca la última versión en GitHub y la instala.
func updateCmd(args []string) int {
	ctx := context.Background()
	c := update.NewClient()
	if cfg, err := config.Load(config.ConfigPath()); err == nil {
		c.Prerelease = cfg.UpdatePrefs().Prerelease
	}
	if hasFlag(args, "--pre") {
		c.Prerelease = true
	}
	fmt.Printf("Versión actual: %s · buscando en github.com/%s…\n", version, c.Repo)
	st, rel, err := c.Check(ctx, config.UpdateStatusPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	if !st.Available {
		fmt.Printf("Estás al día (la última versión publicada es la %s).\n", st.Latest)
		return 0
	}
	fmt.Printf("Hay una versión nueva: %s\n%s\n", st.Latest, update.FirstLines(st.Notes, 8))
	if hasFlag(args, "--check") {
		return 0
	}
	fmt.Println("Descargando y verificando…")
	exe, err := update.Prepare(ctx, c, rel, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	update.MarkPending(st.Latest)
	if err := update.Install(exe, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

// uninstallApp es lo que ejecuta "Aplicaciones instaladas" de Windows.
func uninstallApp(args []string) int {
	if !hasFlag(args, "--quiet", "/quiet", "-q") {
		return ui([]string{"--page", "settings", "--uninstall", "--fresh"})
	}
	err := setup.Uninstall(setup.UninstallOptions{KeepData: hasFlag(args, "--keep-data")}, unblockAll, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

func unblockAll(out io.Writer) error {
	var buf bytes.Buffer
	err := app.UnblockAll(&buf)
	_, _ = io.Copy(out, &buf)
	return err
}

// setupAdapter conecta internal/setup con la interfaz.
type setupAdapter struct{}

func (setupAdapter) Info() gui.SetupInfo {
	i := setup.Current()
	return gui.SetupInfo{Installed: i.Installed, Version: i.Version, Dir: i.Dir, RunningFrom: i.RunningFrom, TrayAtLogon: i.TrayAtLogon, Desktop: i.Desktop}
}

func (setupAdapter) Install(o gui.SetupOptions, out io.Writer) error {
	return setup.Install(setup.Options{Version: version, DesktopShortcut: o.Desktop, TrayAtLogon: o.Tray, StartTrayNow: o.Tray}, out)
}

func (setupAdapter) Uninstall(keepData bool, out io.Writer) error {
	return setup.Uninstall(setup.UninstallOptions{KeepData: keepData}, unblockAll, out)
}

func (setupAdapter) SetTrayAtLogon(on bool) error {
	if err := setup.SetTrayAtLogon(on); err != nil {
		return err
	}
	if !on {
		setup.StopTrayAgents()
		return nil
	}
	exe := config.InstalledExe()
	if _, err := os.Stat(exe); err != nil {
		exe, _ = os.Executable()
	}
	return setup.StartTrayForUser(exe)
}

func (setupAdapter) TestNotification() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	code, err := setup.RunAsShellUser(exe, "notify-test --quiet", 30*time.Second)
	switch {
	case err != nil:
		return fmt.Errorf("no se pudo enviar el aviso: %w", err)
	case code == 0:
		return nil
	case code == 2:
		return errors.New("Windows no ha mostrado el aviso. Revisa Configuración → Sistema → Notificaciones: que estén activadas, que «No molestar» esté desactivado y que AppGuard tenga permiso")
	}
	return fmt.Errorf("el aviso de prueba terminó con el código %d", code)
}

func (setupAdapter) LaunchInstalled() error {
	c := exec.Command(config.InstalledExe(), "ui", "--fresh")
	c.Dir = config.InstallDir()
	return c.Start()
}
