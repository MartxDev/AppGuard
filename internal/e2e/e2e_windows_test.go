//go:build e2e && windows

package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"

	"appguard/internal/app"
	"appguard/internal/config"
	"appguard/internal/inventory"
	"appguard/internal/logx"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// Lo que instala cmd/fakeintrusive (debe coincidir con sus constantes).
const (
	displayName = "FakeIntrusive Test App"
	svcName     = "FakeIntrusiveSvc"
	taskName    = `FakeIntrusive\Updater`
	uninstKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\FakeIntrusive`
	runKey      = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	appKey      = `SOFTWARE\FakeIntrusive`
)

var (
	backend = app.Backend{}
	fakeExe string // fakeintrusive.exe compilado para la prueba
)

func installDir() string { return filepath.Join(os.Getenv("ProgramFiles"), "FakeIntrusive") }

func TestMain(m *testing.M) {
	if os.Getenv("APPGUARD_E2E") != "1" {
		fmt.Println("e2e: omitidas (define APPGUARD_E2E=1, solo en una VM desechable)")
		os.Exit(0)
	}
	if !winutil.IsElevated() {
		fmt.Println("e2e: hacen falta permisos de administrador")
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "appguard-e2e")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fakeExe = filepath.Join(dir, "fakeintrusive.exe")
	if out, err := exec.Command("go", "build", "-o", fakeExe, "../../cmd/fakeintrusive").CombinedOutput(); err != nil {
		fmt.Printf("e2e: no se pudo compilar fakeintrusive: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fake ejecuta fakeintrusive con los argumentos dados.
func fake(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command(fakeExe, args...).CombinedOutput()
	t.Logf("fakeintrusive %s:\n%s", strings.Join(args, " "), out)
	return string(out), err
}

func logTo(t *testing.T) func(logx.Entry) {
	return func(e logx.Entry) { t.Logf("  %v", e) }
}

// eventually reintenta check hasta que no devuelva error o pase el tiempo.
func eventually(t *testing.T, what string, wait time.Duration, check func() error) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func fakeProcs() []inventory.ProcGroup {
	gs, _ := inventory.ProcessGroups()
	var out []inventory.ProcGroup
	for _, g := range gs {
		if g.Path != "" && wpath.HasPrefix(g.Path, installDir()) {
			out = append(out, g)
		}
	}
	return out
}

func keyExists(path string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err == nil {
		k.Close()
	}
	return err == nil
}

func runValueExists() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, runKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("FakeIntrusive")
	return err == nil
}

func serviceExists() bool {
	m, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		return false
	}
	s.Close()
	return true
}

func taskExists() bool {
	return exec.Command("schtasks.exe", "/Query", "/TN", taskName).Run() == nil
}

func hasExe(dir string) bool {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
			return true
		}
	}
	return false
}

// noTraces comprueba que no quede nada de la app (salvo, si tombstone, la
// carpeta de instalación vacía y bloqueada).
func noTraces(tombstone bool) error {
	var left []string
	if n := len(fakeProcs()); n > 0 {
		left = append(left, fmt.Sprintf("%d procesos", n))
	}
	if keyExists(uninstKey) {
		left = append(left, "entrada en Programas instalados")
	}
	if keyExists(appKey) {
		left = append(left, `HKLM\`+appKey)
	}
	if runValueExists() {
		left = append(left, "valor Run")
	}
	if serviceExists() {
		left = append(left, "servicio")
	}
	if taskExists() {
		left = append(left, "tarea programada")
	}
	if _, err := os.Stat(installDir()); err == nil && (!tombstone || hasExe(installDir())) {
		left = append(left, "carpeta de instalación")
	}
	if len(left) > 0 {
		return errors.New("quedan: " + strings.Join(left, ", "))
	}
	return nil
}

func findProgram(t *testing.T) inventory.Program {
	t.Helper()
	var found *inventory.Program
	eventually(t, "buscar en Programas instalados", 10*time.Second, func() error {
		ps, err := backend.InstalledPrograms()
		if err != nil {
			return err
		}
		for i := range ps {
			if ps[i].DisplayName == displayName {
				found = &ps[i]
				return nil
			}
		}
		return errors.New("no aparece " + displayName)
	})
	return *found
}

func proposal(t *testing.T, p inventory.Program, action config.Action) config.Target {
	t.Helper()
	prop, err := backend.FromProgram(p)
	if err != nil {
		t.Fatal(err)
	}
	tg := prop.Target
	tg.Action = action
	if errs, warns := backend.Validate(&tg); len(errs) > 0 {
		t.Fatalf("objetivo no válido: %v (avisos: %v)", errs, warns)
	}
	return tg
}

func installFake(t *testing.T, args ...string) {
	t.Helper()
	if _, err := fake(t, append([]string{"install"}, args...)...); err != nil {
		t.Fatalf("fakeintrusive install: %v", err)
	}
	eventually(t, "procesos de fakeintrusive en marcha", 10*time.Second, func() error {
		if len(fakeProcs()) == 0 {
			return errors.New("ninguno")
		}
		return nil
	})
}

// Caso completo, reinstalación, desbloqueo y desinstalación limpia
// (pruebas 1, 2, 6 y 7 del README).
func TestBlockUnblockAndCleanUninstall(t *testing.T) {
	installFake(t)
	p := findProgram(t)

	// 1. Simular no cambia nada.
	tg := proposal(t, p, config.ActionRemove)
	backend.Apply(tg, true, logTo(t))
	if len(fakeProcs()) == 0 || !keyExists(uninstKey) {
		t.Fatal("la simulación ha cambiado algo")
	}

	// 1. Desinstalar a fondo y bloquear.
	res := backend.Apply(tg, false, logTo(t))
	t.Logf("resultado: %+v", res)
	eventually(t, "tras aplicar", 15*time.Second, func() error { return noTraces(true) })
	time.Sleep(2 * time.Second) // los "watch" no deben resucitar
	if err := noTraces(true); err != nil {
		t.Fatalf("ha vuelto: %v", err)
	}

	// 2. Reinstalar falla (IFEO impide arrancar fakeintrusive.exe o la
	// carpeta bloqueada impide copiar el ejecutable).
	if _, err := fake(t, "install"); err == nil {
		t.Fatal("la reinstalación debería fallar")
	}
	if hasExe(installDir()) {
		t.Fatal("la reinstalación ha dejado un ejecutable en la carpeta bloqueada")
	}

	// 6. Desbloquear: después se puede volver a instalar.
	if errs := backend.Unblock(tg, logTo(t)); len(errs) > 0 {
		t.Fatalf("desbloquear: %v", errs)
	}
	installFake(t)

	// 7. Desinstalar limpio: no queda nada y no queda bloqueada.
	un := proposal(t, findProgram(t), config.ActionUninstall)
	backend.Apply(un, false, logTo(t))
	eventually(t, "tras desinstalar limpio", 15*time.Second, func() error { return noTraces(false) })
	if _, err := os.Stat(installDir()); err == nil {
		t.Fatal("la desinstalación limpia ha dejado la carpeta (¿bloqueada?)")
	}
	installFake(t) // se puede volver a instalar
	backend.Apply(proposal(t, findProgram(t), config.ActionUninstall), false, logTo(t))
	eventually(t, "limpieza final", 15*time.Second, func() error { return noTraces(false) })
}

// Desinstalador roto: la limpieza forzada lo quita igual (prueba 4).
func TestBrokenUninstaller(t *testing.T) {
	installFake(t, "--broken-uninstaller")
	backend.Apply(proposal(t, findProgram(t), config.ActionUninstall), false, logTo(t))
	eventually(t, "tras desinstalar", 15*time.Second, func() error { return noTraces(false) })
}

// App que ya no sale en Programas instalados y cambia de nombre: una regla
// por carpeta finaliza todos sus procesos (prueba 3).
func TestRuleByPathRandomNames(t *testing.T) {
	installFake(t, "--no-uninstall-entry", "--random-names")
	rule := config.ProcessRule{Path: `*\FakeIntrusive\*`}
	if err := backend.ValidateRule(rule); err != nil {
		t.Fatalf("regla rechazada: %v", err)
	}
	prop, err := backend.FromRule(rule, "FakeIntrusive (regla)")
	if err != nil {
		t.Fatal(err)
	}
	tg := prop.Target
	tg.Action = config.ActionKill
	tg.BlockIFEO = false // los nombres son aleatorios: el bloqueo por nombre no aplica
	backend.Apply(tg, false, logTo(t))
	eventually(t, "procesos finalizados", 10*time.Second, func() error {
		if n := len(fakeProcs()); n > 0 {
			return fmt.Errorf("quedan %d", n)
		}
		return nil
	})
	// Limpieza: la persistencia (Run, tarea, servicio) los relanzaría.
	tg.Action = config.ActionUninstall
	tg.InstallDirs = append(tg.InstallDirs, installDir())
	backend.Apply(tg, false, logTo(t))
	_, _ = fake(t, "uninstall")
}
