//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"appguard/internal/config"
	"appguard/internal/enforce"
	"appguard/internal/logx"
)

// newTestEngine usa un ProgramData temporal con una app bloqueada por IFEO.
func newTestEngine(t *testing.T) *Engine {
	t.Setenv("ProgramData", t.TempDir())
	tg := config.Target{ID: "fake", DisplayName: "FakeIntrusive", Action: config.ActionRemove, Enabled: true,
		IFEONames: []string{"fakeintrusive.exe"}}
	cfg := config.Default()
	cfg.Targets = []config.Target{tg}
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(config.ConfigPath(), cfg); err != nil {
		t.Fatal(err)
	}
	log := logx.New(filepath.Join(t.TempDir(), "engine.log"))
	t.Cleanup(func() { log.Close() })
	e := &Engine{log: log, state: config.LoadState(config.StatePath()), cfg: cfg}
	e.targets = []compiled{{t: tg}}
	return e
}

func TestBlockedLaunchesAreCounted(t *testing.T) {
	e := newTestEngine(t)
	lines := []string{
		`2026-12-03 11:18:00 bloqueado C:\dist\fakeintrusive.exe status (usuario PC\yo)`,
		`2026-12-03 11:18:10 bloqueado "C:\dist\FakeIntrusive.exe" install (usuario PC\yo)`,
		`2026-12-03 11:18:20 bloqueado C:\otra\app.exe (usuario PC\yo)`,
		`línea rota`,
	}
	e.countBlocked(lines, true)
	e.saveState()
	// Al reiniciar el servicio se vuelve a leer el archivo: no cuenta dos veces.
	e.countBlocked(lines, true)
	e.saveState()
	st := config.LoadState(config.StatePath()).Get("fake")
	if st.Blocked != 2 {
		t.Fatalf("aperturas bloqueadas = %d, quiero 2", st.Blocked)
	}
	want := time.Date(2026, 12, 3, 11, 18, 10, 0, time.Local)
	if !st.LastBlocked.Equal(want) || !st.LastActivity().Equal(want) {
		t.Fatalf("última apertura bloqueada = %v", st.LastBlocked)
	}
}

// El servicio y la interfaz anotan a la vez: no se pisan.
func TestStateMergesWithInterface(t *testing.T) {
	e := newTestEngine(t)
	e.mutate("fake", func(st *config.TargetState) { st.Kills += 3 })
	// Mientras tanto, la interfaz aplica la app a mano.
	now := time.Now()
	if _, err := config.UpdateState(config.StatePath(), func(s *config.State) {
		RecordEnforce(s.Get("fake"), now, nil, &enforce.Report{Killed: []string{"a.exe (1)"}})
	}); err != nil {
		t.Fatal(err)
	}
	e.saveState()
	st := config.LoadState(config.StatePath()).Get("fake")
	if st.Kills != 4 || st.Enforcements != 1 || !st.LastEnforce.Equal(now.Round(0)) && st.LastEnforce.IsZero() {
		t.Fatalf("estado mezclado incorrecto: %+v", st)
	}
	// Sin cambios propios, el servicio recoge lo que escriba la interfaz.
	time.Sleep(20 * time.Millisecond)
	if _, err := config.UpdateState(config.StatePath(), func(s *config.State) { s.Get("fake").Enforcements++ }); err != nil {
		t.Fatal(err)
	}
	e.saveState()
	e.stateMu.Lock()
	got := e.state.Get("fake").Enforcements
	e.stateMu.Unlock()
	if got != 2 {
		t.Fatalf("el servicio no recogió la aplicación de la interfaz: %d", got)
	}
	// Los objetivos que ya no existen se podan.
	e.mutate("borrado", func(st *config.TargetState) { st.Kills++ })
	e.saveState()
	if _, ok := config.LoadState(config.StatePath()).Targets["borrado"]; ok {
		t.Fatal("el estado de un objetivo que no existe debía podarse")
	}
}
