package catalog

import (
	"sort"
	"testing"

	"appguard/internal/config"
	"appguard/internal/inventory"
	"appguard/internal/safety"
)

func TestEntriesAreValidAndSafe(t *testing.T) {
	roots := safety.DefaultRoots()
	ids := map[string]bool{}
	var names []string
	for _, e := range Entries {
		if e.ID == "" || e.Name == "" || e.Why == "" || len(e.DisplayNames) == 0 || len(e.Rules) == 0 {
			t.Errorf("%q incompleta", e.ID)
		}
		if ids[e.ID] {
			t.Errorf("id repetido %q", e.ID)
		}
		ids[e.ID] = true
		names = append(names, e.Name)
		for _, r := range e.Rules {
			if err := safety.ValidateRule(r, roots); err != nil {
				t.Errorf("%s: regla %v rechazada: %v", e.ID, r, err)
			}
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Error("el catálogo debe estar ordenado por nombre")
	}
}

func TestDetect(t *testing.T) {
	progs := []inventory.Program{{DisplayName: "Wave Browser"}, {DisplayName: "Mozilla Firefox"}}
	groups := []inventory.ProcGroup{
		{Name: "onelaunch.exe", Path: `C:\Users\a\AppData\Local\OneLaunch\5.1\onelaunch.exe`, PIDs: []uint32{1, 2}},
		{Name: "firefox.exe", Path: `C:\Program Files\Mozilla Firefox\firefox.exe`, PIDs: []uint32{3}},
	}
	m := Detect(progs, groups)
	if len(m) != 2 {
		t.Fatalf("%+v", m)
	}
	if len(m["wave-browser"].Programs) != 1 || m["onelaunch"].Procs != 2 {
		t.Fatalf("%+v", m)
	}
}

func TestApply(t *testing.T) {
	e := Entries[0]
	tg := config.Target{}
	e.Apply(&tg)
	if tg.DisplayName != e.Name || tg.MatchDisplayName != e.DisplayNames[0] || len(tg.ProcessRules) != len(e.Rules) || tg.Notes == "" {
		t.Fatalf("%+v", tg)
	}
}
