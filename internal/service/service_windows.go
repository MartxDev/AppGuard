//go:build windows

// Package service instala, controla y ejecuta AppGuard como servicio de
// Windows (LocalSystem, inicio automático, reinicio si falla).
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"appguard/internal/config"
	"appguard/internal/engine"
	"appguard/internal/logx"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// IsService indica si el proceso lo ha lanzado el SCM.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

type handler struct{}

func (h *handler) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown | svc.AcceptParamChange | svc.AcceptSessionChange
	s <- svc.Status{State: svc.StartPending}
	log := logx.New(config.LogPath())
	defer log.Close()
	if el, err := eventlog.Open(config.ServiceName); err == nil {
		log.SetEventSink(el)
		defer el.Close()
	}
	eng := engine.New(log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	s <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				s <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
				}
				return false, 0
			case svc.ParamChange:
				go eng.Reload()
				s <- svc.Status{State: svc.Running, Accepts: accepts}
			case svc.SessionChange:
				if c.EventType == 0x5 || c.EventType == 0x1 { // WTS_SESSION_LOGON / CONSOLE_CONNECT
					go eng.SessionChanged()
				}
			}
		case err := <-done:
			cancel()
			if err != nil {
				log.Errorf("el motor terminó con error: %v", err)
				return true, 1 // el SCM aplicará las acciones de recuperación
			}
			return false, 0
		}
	}
}

// Run ejecuta el servicio (llamado por el SCM).
func Run() error { return svc.Run(config.ServiceName, &handler{}) }

// RunConsole ejecuta el motor en primer plano (depuración) hasta Ctrl+C.
func RunConsole(out io.Writer, verbose bool) error {
	log := logx.New(config.LogPath())
	defer log.Close()
	log.SetConsole(out)
	if verbose {
		log.SetLevel(logx.Debug)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	return engine.New(log).Run(ctx)
}

func connect() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, fmt.Errorf("no se pudo conectar con el administrador de servicios (¿ejecutas como administrador?): %w", err)
	}
	return m, nil
}

// Status devuelve un texto con el estado del servicio.
func Status() string {
	m, err := connect()
	if err != nil {
		return "desconocido"
	}
	defer m.Disconnect()
	s, err := m.OpenService(config.ServiceName)
	if err != nil {
		return "no instalado"
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return "desconocido"
	}
	switch st.State {
	case svc.Running:
		return "en ejecución"
	case svc.Stopped:
		return "detenido"
	case svc.StartPending:
		return "iniciándose"
	case svc.StopPending:
		return "deteniéndose"
	}
	return fmt.Sprintf("estado %d", st.State)
}

// IsInstalled indica si el servicio existe.
func IsInstalled() bool { return Status() != "no instalado" }

// IsRunning indica si el servicio está en ejecución.
func IsRunning() bool { return Status() == "en ejecución" }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// PrepareDataDir crea C:\ProgramData\AppGuard con permisos solo para
// administradores y SYSTEM (los usuarios pueden leer). blocked.log admite
// escritura de cualquier usuario autenticado: lo usa el bloqueo IFEO, que se
// ejecuta con la cuenta de quien intenta abrir la app.
func PrepareDataDir() error {
	for _, d := range []string{config.DataDir(), config.LogDir(), config.BackupDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := winutil.SetFileSecurity(config.DataDir(), "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)"); err != nil {
		return err
	}
	bl := BlockedLogPath()
	if f, err := os.OpenFile(bl, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		f.Close()
	}
	return winutil.SetFileSecurity(bl, "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x12019f;;;AU)")
}

// BlockedLogPath es el registro de ejecuciones bloqueadas por IFEO.
func BlockedLogPath() string { return wpath.Join(config.LogDir(), "blocked.log") }

// Install instala (o actualiza) el servicio y lo inicia.
func Install(out io.Writer) error {
	if !winutil.IsElevated() {
		return errors.New("hace falta ejecutar como administrador")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := PrepareDataDir(); err != nil {
		return fmt.Errorf("carpeta de datos: %w", err)
	}
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	dst := config.InstalledExe()
	s, err := m.OpenService(config.ServiceName)
	exists := err == nil
	if exists {
		if st, err := s.Query(); err == nil && st.State != svc.Stopped {
			fmt.Fprintln(out, "Deteniendo el servicio para actualizarlo…")
			_, _ = s.Control(svc.Stop)
			waitState(s, svc.Stopped, 20*time.Second)
		}
	}
	if !wpath.Equal(self, dst) {
		fmt.Fprintf(out, "Copiando %s -> %s\n", self, dst)
		if err := copyFile(self, dst); err != nil {
			if exists {
				s.Close()
			}
			return fmt.Errorf("no se pudo copiar el ejecutable: %w", err)
		}
	}
	cfg := mgr.Config{
		DisplayName:  config.ServiceDisplayName,
		Description:  config.ServiceDescription,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	}
	if exists {
		cur, err := s.Config()
		if err == nil {
			cur.BinaryPathName = `"` + dst + `" run`
			cur.DisplayName, cur.Description, cur.StartType = cfg.DisplayName, cfg.Description, cfg.StartType
			if err := s.UpdateConfig(cur); err != nil {
				s.Close()
				return err
			}
		}
	} else {
		s, err = m.CreateService(config.ServiceName, dst, cfg, "run")
		if err != nil {
			return fmt.Errorf("no se pudo crear el servicio: %w", err)
		}
		fmt.Fprintln(out, "Servicio creado.")
	}
	defer s.Close()
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 86400)
	_ = s.SetRecoveryActionsOnNonCrashFailures(true)
	if err := eventlog.InstallAsEventCreate(config.ServiceName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil &&
		!strings.Contains(err.Error(), "exists") {
		fmt.Fprintf(out, "Aviso: no se registró la fuente del Visor de eventos: %v\n", err)
	}
	if err := s.Start("run"); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("servicio instalado pero no se pudo iniciar: %w", err)
	}
	waitState(s, svc.Running, 15*time.Second)
	fmt.Fprintln(out, "Servicio AppGuard instalado e iniciado.")
	return nil
}

func waitState(s *mgr.Service, want svc.State, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil || st.State == want {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// Start inicia el servicio.
func Start() error {
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(config.ServiceName)
	if err != nil {
		return errors.New("el servicio no está instalado")
	}
	defer s.Close()
	if err := s.Start("run"); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	waitState(s, svc.Running, 15*time.Second)
	return nil
}

// Stop detiene el servicio.
func Stop() error {
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(config.ServiceName)
	if err != nil {
		return errors.New("el servicio no está instalado")
	}
	defer s.Close()
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	waitState(s, svc.Stopped, 20*time.Second)
	return nil
}

// NotifyReload pide al servicio que relea la configuración.
func NotifyReload() error {
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(config.ServiceName)
	if err != nil {
		return nil // no instalado: nada que avisar
	}
	defer s.Close()
	if _, err := s.Control(svc.ParamChange); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	return nil
}

// Uninstall detiene y borra el servicio. Con purge=true también borra la
// carpeta de datos y el ejecutable instalado (los bloqueos deben quitarse
// antes con UnblockAll).
func Uninstall(out io.Writer, purge bool) error {
	if !winutil.IsElevated() {
		return errors.New("hace falta ejecutar como administrador")
	}
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s, err := m.OpenService(config.ServiceName); err == nil {
		_, _ = s.Control(svc.Stop)
		waitState(s, svc.Stopped, 20*time.Second)
		if err := s.Delete(); err != nil {
			s.Close()
			return fmt.Errorf("no se pudo borrar el servicio: %w", err)
		}
		s.Close()
		fmt.Fprintln(out, "Servicio eliminado.")
	} else {
		fmt.Fprintln(out, "El servicio no estaba instalado.")
	}
	_ = eventlog.Remove(config.ServiceName)
	if !purge {
		return nil
	}
	if _, err := winutil.ForceRemoveAll(config.DataDir()); err != nil {
		fmt.Fprintf(out, "Aviso: %v\n", err)
	}
	self, _ := os.Executable()
	if wpath.HasPrefix(self, config.InstallDir()) {
		_ = winutil.DeleteOnReboot(config.InstalledExe())
		_ = winutil.DeleteOnReboot(config.InstallDir())
		fmt.Fprintln(out, "El ejecutable instalado se borrará al reiniciar.")
	} else if _, err := winutil.ForceRemoveAll(config.InstallDir()); err != nil {
		fmt.Fprintf(out, "Aviso: %v\n", err)
	}
	fmt.Fprintln(out, "Datos de AppGuard eliminados.")
	return nil
}
