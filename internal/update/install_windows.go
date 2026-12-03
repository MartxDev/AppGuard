//go:build windows

package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"appguard/internal/config"
	"appguard/internal/events"
	"appguard/internal/logx"
)

// VerifyExe ejecuta "exe version" y comprueba que arranca en este equipo y
// que es la versión esperada (descarta binarios dañados o equivocados).
func VerifyExe(exe, want string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, exe, "version")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("la versión descargada no arranca: %v", err)
	}
	f := strings.Fields(out.String())
	if len(f) < 2 || !strings.EqualFold(f[0], "AppGuard") || !Same(f[len(f)-1], want) {
		return fmt.Errorf("la versión descargada dice ser %q y se esperaba %s", strings.TrimSpace(out.String()), want)
	}
	return nil
}

func setupCmd(exe string) *exec.Cmd {
	c := exec.Command(exe, "setup", "--quiet", "--update")
	c.Dir = filepath.Dir(exe)
	return c
}

// Install instala exe esperando a que termine y copiando su salida a out
// (lo usa la interfaz, que ya está elevada).
func Install(exe string, out io.Writer) error {
	c := setupCmd(exe)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	c.Stdout, c.Stderr = out, out
	if err := c.Run(); err != nil {
		return fmt.Errorf("el instalador terminó con error: %v", err)
	}
	return nil
}

// startDetached lanza la instalación sin esperar: la usa el servicio, que se
// detendrá durante la propia actualización.
func startDetached(exe string) error {
	logf, err := os.OpenFile(filepath.Join(config.UpdatesDir(), "install.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()
	c := setupCmd(exe)
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// Prepare descarga y verifica la última versión para este equipo.
func Prepare(ctx context.Context, c *Client, rel *Release, progress Progress) (string, error) {
	dir := config.UpdatesDir()
	p, err := c.Download(ctx, rel, runtime.GOARCH, dir, progress)
	if err != nil {
		return "", err
	}
	if err := VerifyExe(p, rel.Version()); err != nil {
		_ = os.Remove(p)
		return "", err
	}
	Cleanup(dir, p)
	return p, nil
}

// MarkPending anota que se va a instalar version (para avisar al terminar).
func MarkPending(version string) {
	path := config.UpdateStatusPath()
	st := LoadStatus(path)
	st.Pending, st.PendingAt = version, time.Now()
	_ = SaveStatus(path, st)
}

const (
	firstCheck   = 2 * time.Minute
	checkEvery   = 6 * time.Hour
	retryAfter   = time.Hour
	pendingLimit = 20 * time.Minute
)

// RunLoop es el actualizador del servicio: comprueba al poco de arrancar y
// después cada 6 h; según los ajustes avisa o instala solo. Bloquea hasta
// que se cancela ctx.
func RunLoop(ctx context.Context, log *logx.Logger, emit func(events.Event)) {
	Cleanup(config.UpdatesDir(), "")
	finishPending(log, emit)
	wait := firstCheck
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if err := checkOnce(ctx, log, emit); err != nil {
			if !errors.Is(err, ErrNoRelease) {
				log.Warnf("actualizaciones: %v", err)
			}
			wait = retryAfter
		}
	}
}

// finishPending revisa una instalación anterior: si esta es ya la versión
// nueva, avisa; si no, la da por fallida (no se reintenta sola).
func finishPending(log *logx.Logger, emit func(events.Event)) {
	path := config.UpdateStatusPath()
	st := LoadStatus(path)
	if st.Pending == "" {
		return
	}
	switch {
	case Same(st.Pending, Current()):
		log.Eventf(logx.Info, "AppGuard se ha actualizado a la versión %s", st.Pending)
		emit(events.Event{Kind: events.KindUpdated, Detail: st.Pending})
		st.Available, st.Failed = false, ""
	case time.Since(st.PendingAt) > pendingLimit:
		log.Eventf(logx.Warn, "la actualización a la versión %s no se completó; se mantiene la %s", st.Pending, Current())
		st.Failed = st.Pending
	default:
		return // aún en curso
	}
	st.Pending = ""
	_ = SaveStatus(path, st)
}

func checkOnce(ctx context.Context, log *logx.Logger, emit func(events.Event)) error {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		cfg = config.Default()
	}
	prefs := cfg.UpdatePrefs()
	if !prefs.AutoCheck {
		return nil
	}
	c := NewClient()
	c.Prerelease = prefs.Prerelease
	path := config.UpdateStatusPath()
	st, rel, err := c.Check(ctx, path)
	if err != nil {
		return err
	}
	if !st.Available {
		return nil
	}
	cur := Current()
	if prefs.AutoInstall && !IsDev(cur) && st.Failed != st.Latest && st.Pending == "" {
		log.Infof("actualizaciones: descargando la versión %s", st.Latest)
		exe, err := Prepare(ctx, c, rel, nil)
		if err != nil {
			st.Failed = st.Latest
			_ = SaveStatus(path, st)
			return fmt.Errorf("no se pudo preparar la versión %s: %w", st.Latest, err)
		}
		MarkPending(st.Latest)
		log.Eventf(logx.Info, "Instalando la actualización %s (versión actual %s)", st.Latest, cur)
		if err := startDetached(exe); err != nil {
			st = LoadStatus(path)
			st.Pending, st.Failed = "", st.Latest
			_ = SaveStatus(path, st)
			return fmt.Errorf("no se pudo iniciar la instalación: %w", err)
		}
		return nil // el instalador detendrá y reiniciará este servicio
	}
	if st.Notified != st.Latest {
		emit(events.Event{Kind: events.KindUpdateAvailable, Detail: st.Latest})
		st = LoadStatus(path)
		st.Notified = st.Latest
		_ = SaveStatus(path, st)
	}
	return nil
}
