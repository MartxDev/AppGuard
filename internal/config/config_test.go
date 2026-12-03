package config

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "config.json")
	c, err := Load(p)
	if err != nil || len(c.Targets) != 0 || c.PollIntervalMs != 1500 {
		t.Fatalf("Load por defecto: %+v %v", c, err)
	}
	c.Upsert(Target{DisplayName: "Foo App", Enabled: true, ProcessRules: []ProcessRule{{Name: "foo.exe"}},
		InstallDirs: []string{`C:\Foo`, `c:\foo`}})
	c.PollIntervalMs = 10
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	c2, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.Targets) != 1 || c2.PollIntervalMs != 200 || c2.Targets[0].Action != ActionRemove {
		t.Fatalf("Load: %+v", c2)
	}
	tg := c2.Targets[0]
	if !strings.HasPrefix(tg.ID, "foo-app-") || len(tg.InstallDirs) != 1 {
		t.Fatalf("Normalize: %+v", tg)
	}
	if !c2.Remove(tg.ID) || len(c2.Targets) != 0 {
		t.Fatal("Remove")
	}
}

func TestState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := LoadState(p)
	s.Get("a").Kills = 3
	if err := SaveState(p, s); err != nil {
		t.Fatal(err)
	}
	if LoadState(p).Get("a").Kills != 3 {
		t.Fatal("state")
	}
}

func TestNormalizeDedupe(t *testing.T) {
	c := &Config{Targets: []Target{{
		DisplayName:  "x",
		InstallDirs:  []string{`C:\A`},
		ExtraPaths:   []string{`c:\a`, `C:\B`},
		RunEntries:   []RunEntry{{Key: "K", Name: "n"}, {Key: "k", Name: "N"}},
		ProcessRules: []ProcessRule{{Name: "a.exe"}, {Name: "a.exe"}, {}},
	}}}
	c.Normalize()
	tg := c.Targets[0]
	if len(tg.ExtraPaths) != 1 || len(tg.RunEntries) != 1 || len(tg.ProcessRules) != 1 {
		t.Fatalf("dedupe: %+v", tg)
	}
}

func TestNotificationsDefault(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	c, _ := Load(p)
	if n := c.Notify(); !n.Enabled || !n.Kills || !n.BlockedLaunch || !n.Removals {
		t.Fatalf("por defecto deben estar activos: %+v", n)
	}
	c.Notifications.Enabled = false
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	c2, _ := Load(p)
	if c2.Notify().Enabled || !c2.Notify().Kills {
		t.Fatalf("no se conservó el ajuste: %+v", c2.Notify())
	}
	var nilCfg *Config
	if !nilCfg.Notify().Enabled {
		t.Fatal("config nil")
	}
}

func TestUninstallActionNotWatched(t *testing.T) {
	c := &Config{Targets: []Target{
		{DisplayName: "a", Enabled: true, Action: ActionUninstall},
		{DisplayName: "b", Enabled: true, Action: ActionKill},
		{DisplayName: "c", Enabled: true, Action: "rara"},
	}}
	c.Normalize()
	if c.Targets[0].Action != ActionUninstall || c.Targets[2].Action != ActionRemove {
		t.Fatalf("Normalize: %+v", c.Targets)
	}
	en := c.Enabled()
	if len(en) != 2 || en[0].DisplayName != "b" {
		t.Fatalf("Enabled no debe incluir desinstalaciones puntuales: %+v", en)
	}
	if !ActionUninstall.Removes() || ActionUninstall.Watches() || ActionKill.Removes() {
		t.Fatal("Removes/Watches")
	}
}

func TestUpdateStateConcurrent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := UpdateState(p, func(s *State) { s.Get("x").Kills++ }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := LoadState(p).Get("x").Kills; got != 20 {
		t.Fatalf("se perdieron actualizaciones: %d de 20", got)
	}
	st := &TargetState{LastDetected: time.Unix(100, 0), LastBlocked: time.Unix(200, 0)}
	if !st.LastActivity().Equal(time.Unix(200, 0)) {
		t.Fatal("LastActivity debe tener en cuenta las aperturas bloqueadas")
	}
}

func TestMergeTargets(t *testing.T) {
	c := Default()
	c.Targets = []Target{{ID: "a", DisplayName: "A"}, {ID: "b", DisplayName: "B"}}
	off := false
	c.RestorePoint = &off
	src := &Config{Targets: []Target{{ID: "b", DisplayName: "B2"}, {ID: "c", DisplayName: "C"}}}
	added, replaced := c.MergeTargets(src)
	if added != 1 || replaced != 1 || len(c.Targets) != 3 || c.Targets[1].DisplayName != "B2" {
		t.Fatalf("added=%d replaced=%d %+v", added, replaced, c.Targets)
	}
	if c.WantsRestorePoint() {
		t.Fatal("se ha perdido el ajuste del punto de restauración")
	}
	if !Default().WantsRestorePoint() {
		t.Fatal("por defecto se crea el punto de restauración")
	}
}
