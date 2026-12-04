//go:build windows

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/eventlog"

	"appguard/internal/app"
	"appguard/internal/config"
	"appguard/internal/enforce"
	"appguard/internal/gui"
	"appguard/internal/logx"
	"appguard/internal/service"
	"appguard/internal/tray"
	"appguard/internal/winutil"
)

func needsAdmin(cmd string, args []string) bool {
	switch cmd {
	case "ui":
		return !hasFlag(args, "--demo")
	case "install", "uninstall", "start", "stop", "apply", "unblock", "setup", "uninstall-app":
		return true
	case "update":
		return !hasFlag(args, "--check")
	case "run":
		return !service.IsService()
	case "space":
		return len(args) > 0 && strings.EqualFold(args[0], "clean") && !hasFlag(args, "--dry-run")
	}
	return false
}

func run(cmd string, args []string) int {
	if service.IsService() {
		if err := service.Run(); err != nil {
			return 1
		}
		return 0
	}
	switch cmd {
	case "blocked":
		return blocked(args)
	case "tray":
		return trayAgent()
	case "notify-test":
		if !hasFlag(args, "--quiet") {
			attachConsole()
		}
		return notifyTest()
	}
	console := consoleCmd(cmd, args)
	// Si la interfaz ya está abierta, se trae al frente (sin pedir UAC otra vez).
	if cmd == "ui" && !console && !hasFlag(args, "--fresh") && gui.FocusExisting() {
		return 0
	}
	pause := hasFlag(args, "--pause")
	if needsAdmin(cmd, args) && !winutil.IsElevated() {
		relaunch := append([]string{cmd}, args...)
		if console && !pause {
			relaunch = append(relaunch, "--pause")
		}
		if err := winutil.RelaunchElevated(relaunch); err != nil {
			if console {
				ensureConsole(false)
				fmt.Fprintln(os.Stderr, "Hacen falta permisos de administrador:", err)
			} else {
				messageBox("AppGuard necesita permisos de administrador para vigilar y bloquear apps.\n\n"+err.Error(), true)
			}
			return 1
		}
		return 0
	}
	if console && ensureConsole(cmd == "ui") {
		pause = true
	}
	code := dispatch(cmd, args)
	if pause {
		fmt.Print("\nPulsa Enter para cerrar…")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return code
}

func dispatch(cmd string, args []string) int {
	fail := func(err error) int {
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			return 1
		}
		return 0
	}
	switch cmd {
	case "ui":
		return ui(args)
	case "setup":
		return setupCmd(args)
	case "uninstall-app":
		return uninstallApp(args)
	case "update":
		return updateCmd(args)
	case "install":
		return fail(service.Install(os.Stdout))
	case "uninstall":
		purge := hasFlag(args, "--purge")
		if purge {
			var buf bytes.Buffer
			err := app.UnblockAll(&buf)
			fmt.Print(buf.String())
			if err != nil {
				return fail(err)
			}
		}
		return fail(service.Uninstall(os.Stdout, purge))
	case "start":
		return fail(service.Start())
	case "stop":
		return fail(service.Stop())
	case "status":
		fmt.Println("Servicio:", service.Status())
		return 0
	case "list":
		return list()
	case "space":
		return spaceCmd(args)
	case "apply":
		return apply(args)
	case "unblock":
		return unblock(args)
	case "run":
		if !hasFlag(args, "--console") {
			fmt.Println("El modo servicio lo lanza Windows. Para depurar en primer plano usa: appguard run --console [-v]")
			return 2
		}
		fmt.Println("Vigilando en primer plano. Ctrl+C para salir.")
		return fail(service.RunConsole(os.Stdout, hasFlag(args, "-v", "--verbose")))
	}
	fmt.Fprintf(os.Stderr, "Comando desconocido: %s\n\n", cmd)
	fmt.Printf(usage, version)
	return 2
}

func list() int {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	st := config.LoadState(config.StatePath())
	if len(cfg.Targets) == 0 {
		fmt.Println("No hay apps vigiladas. Abre la interfaz con: appguard")
		return 0
	}
	for _, t := range cfg.Targets {
		s := st.Get(t.ID)
		state := "activo"
		if !t.Enabled {
			state = "en pausa"
		}
		fmt.Printf("%-28s %-40s %-9s finalizados=%d aplicaciones=%d\n", t.ID, t.DisplayName, state, s.Kills, s.Enforcements)
		fmt.Printf("    %s\n", t.Action.Label())
	}
	return 0
}

func selectTargets(cfg *config.Config, names []string) []config.Target {
	if len(names) == 0 {
		return cfg.Enabled()
	}
	var out []config.Target
	for _, t := range cfg.Targets {
		for _, n := range names {
			if strings.EqualFold(t.ID, n) || strings.EqualFold(t.DisplayName, n) {
				out = append(out, t)
			}
		}
	}
	return out
}

func apply(args []string) int {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	ts := selectTargets(cfg, positional(args))
	if len(ts) == 0 {
		fmt.Println("No hay objetivos que aplicar (usa 'appguard list').")
		return 1
	}
	log := logx.New(config.LogPath())
	defer log.Close()
	log.SetConsole(os.Stdout)
	dry := hasFlag(args, "--dry-run", "--simular")
	code := 0
	for _, t := range ts {
		rep := enforce.Enforce(t, enforce.Options{DryRun: dry, Reason: "línea de comandos", Log: log})
		if len(rep.Errors) > 0 || len(rep.Remaining) > 0 {
			code = 1
		}
	}
	return code
}

func unblock(args []string) int {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	names := positional(args)
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "Indica el id o el nombre (ver 'appguard list').")
		return 2
	}
	ts := selectTargets(cfg, names)
	if len(ts) == 0 {
		fmt.Fprintln(os.Stderr, "No se encontró ese objetivo.")
		return 1
	}
	log := logx.New(config.LogPath())
	defer log.Close()
	log.SetConsole(os.Stdout)
	for _, t := range ts {
		for _, e := range enforce.Unblock(t, log) {
			fmt.Fprintln(os.Stderr, "Aviso:", e)
		}
		cfg.Remove(t.ID)
	}
	if err := config.Save(config.ConfigPath(), cfg); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	_ = service.NotifyReload()
	fmt.Println("Hecho.")
	return 0
}

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	user32           = windows.NewLazySystemDLL("user32.dll")
	procGetConsoleWn = kernel32.NewProc("GetConsoleWindow")
	procShowWindow   = user32.NewProc("ShowWindow")
)

// blocked es lo que ejecuta Windows en lugar de un exe bloqueado por IFEO:
// registra el intento y termina sin lanzar nada.
func blocked(args []string) int {
	if h, _, _ := procGetConsoleWn.Call(); h != 0 {
		_, _, _ = procShowWindow.Call(h, 0) // SW_HIDE
	}
	target := strings.Join(args, " ")
	user := os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	line := fmt.Sprintf("%s bloqueado %s (usuario %s)\r\n", time.Now().Format("2006-01-02 15:04:05"), target, user)
	if f, err := os.OpenFile(service.BlockedLogPath(), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
		_, _ = f.WriteString(line)
		f.Close()
	}
	if el, err := eventlog.Open(config.ServiceName); err == nil {
		_ = el.Warning(10, "AppGuard bloqueó la ejecución de: "+target+" (usuario "+user+")")
		el.Close()
	}
	return 1
}

// trayAgent ejecuta el icono de la bandeja y los avisos (sesión del usuario,
// sin privilegios). Lo lanza el inicio automático que crea el instalador.
func trayAgent() int {
	err := tray.Run(tray.Options{Open: openUI})
	if errors.Is(err, tray.ErrAlreadyRunning) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

// notifyTest envía un aviso de prueba y dice si Windows lo ha mostrado.
func notifyTest() int {
	fmt.Println("Enviando un aviso de prueba a Windows…")
	res, err := tray.TestNote("AppGuard — prueba", "Si ves esto, los avisos de AppGuard funcionan.", 10*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	switch res {
	case tray.NoteShown:
		fmt.Println("Windows ha mostrado el aviso.")
		return 0
	case tray.NoteTimedOut:
		fmt.Println("Windows ha aceptado el aviso pero lo ha cerrado sin mostrarlo.")
	default:
		fmt.Println("Windows no ha respondido: no ha mostrado el aviso.")
	}
	fmt.Println("Revisa Configuración → Sistema → Notificaciones (que estén activadas, sin \"No molestar\" y con AppGuard permitido).")
	return 2
}

// openUI abre la interfaz gráfica (pedirá permisos de administrador).
func openUI(page string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	args := []string{"ui"}
	if page != "" {
		args = append(args, "--page", page)
	}
	_ = exec.Command(exe, args...).Start()
}
