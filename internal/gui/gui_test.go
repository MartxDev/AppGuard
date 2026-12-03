package gui

import (
	"strings"
	"testing"

	"gioui.org/widget"

	"appguard/internal/config"
	"appguard/internal/logx"
)

func TestFoldFuzzy(t *testing.T) {
	if fold("Desinstalación ÚNICA") != "desinstalacion unica" {
		t.Fatalf("fold: %q", fold("Desinstalación ÚNICA"))
	}
	s := fold("Ver actividad · Ctrl+5")
	for _, q := range []string{"", "activ", "ver activ", "ctrl ver"} {
		if !fuzzy(s, q) {
			t.Errorf("fuzzy(%q) debería coincidir", q)
		}
	}
	if fuzzy(s, "ajustes") {
		t.Error("fuzzy no debería coincidir")
	}
}

func TestLineStyle(t *testing.T) {
	cases := []struct {
		lv   logx.Level
		in   string
		ic   iconName
		col  colorName
		want string
	}{
		{logx.Info, "[CoolPDF] ✓ borrado X", icCheck, cnSuccess, "borrado X"},
		{logx.Info, "✗ no se pudo", icX, cnError, "no se pudo"},
		{logx.Info, "[SIMULACIÓN] borraría X", icEye, cnAccent, "borraría X"},
		{logx.Warn, "[App] queda algo", icAlert, cnWarning, "queda algo"},
		{logx.Error, "fallo", icX, cnError, "fallo"},
		{logx.Info, "paso normal", icChevR, cnMuted, "paso normal"},
	}
	for _, c := range cases {
		ic, col, msg := lineStyle(runLine{lv: c.lv, msg: c.in})
		if ic != c.ic || col != c.col || msg != c.want {
			t.Errorf("%q → (%v,%v,%q)", c.in, ic, col, msg)
		}
	}
}

func TestLineWriter(t *testing.T) {
	var got []string
	w := &lineWriter{emit: func(s string) { got = append(got, s) }}
	w.Write([]byte("uno\r\ndo"))
	w.Write([]byte("s\n\n  \ntres"))
	if strings.Join(got, "|") != "uno|dos" {
		t.Fatalf("líneas: %q", got)
	}
}

func TestKeepMask(t *testing.T) {
	s := &reviewSection{checks: make([]widget.Bool, 3)}
	s.checks[0].Value, s.checks[2].Value = true, true
	got := keepMask([]string{"a", "b", "c"}, s)
	if strings.Join(got, ",") != "a,c" {
		t.Fatalf("keepMask: %v", got)
	}
	if len(keepMask([]string{"a"}, nil)) != 1 {
		t.Fatal("sin sección debe conservar todo")
	}
}

func TestReviewUninstallNeverWatches(t *testing.T) {
	a := &App{}
	tg := config.Target{ID: "x", DisplayName: "X", Action: config.ActionRemove, Enabled: true, BlockIFEO: true, Tombstone: true,
		IFEONames: []string{"x.exe"}, InstallDirs: []string{`C:\X`}}
	v := newReview(a, tg, nil, reviewUninstall)
	v.ifeo.Value, v.tomb.Value = true, true // aunque se marcaran, no se aplican
	got := v.target()
	if got.Action != config.ActionUninstall || got.Action.Watches() || got.Enabled || got.BlockIFEO || got.Tombstone {
		t.Fatalf("la desinstalación limpia no debe vigilar ni bloquear: %+v", got)
	}
	if v.section("ifeo") != nil {
		t.Fatal("la desinstalación limpia no ofrece bloqueo IFEO")
	}
	if len(got.InstallDirs) != 1 {
		t.Fatal("debe conservar las carpetas marcadas")
	}
}

func TestPlural(t *testing.T) {
	if plural(1, "regla", "reglas") != "1 regla" || plural(3, "regla", "reglas") != "3 reglas" {
		t.Fatal("plural")
	}
}

func TestParseIcon(t *testing.T) {
	cmds := parseIcon("M3 10 L12 3 H21 Z O 12 12 10 A 1 2 3 -55 235")
	ops := ""
	for _, c := range cmds {
		ops += string(c.op)
	}
	if ops != "MLHZOA" {
		t.Fatalf("órdenes: %q", ops)
	}
	if len(cmds[0].args) != 2 || cmds[0].args[0] != 3 || len(cmds[4].args) != 3 || cmds[5].args[3] != -55 {
		t.Fatalf("argumentos: %+v", cmds)
	}
	// Todos los iconos deben tener órdenes con el nº de argumentos correcto.
	need := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'Z': 0, 'O': 3, 'A': 5}
	for _, ic := range []iconName{icHome, icShield, icBan, icTrash, icActivity, icSliders, icSearch, icPlus, icCheck, icX,
		icChevR, icChevL, icChevD, icPlay, icPause, icRefresh, icBell, icBellOff, icPackage, icCPU, icCode, icFolder,
		icAlert, icInfo, icPower, icTerminal, icExternal, icDownload, icEye, icFile, icUnlock, icEdit, icArrowL,
		icMonitor, icKey, icLayers, icCommand, icClock, icZap, icList, icLogOut, icWinMin, icWinMax, icWinRestore, icWinClose} {
		for _, c := range parseIcon(ic) {
			n := need[c.op]
			if (n == 0 && len(c.args) != 0) || (n > 0 && (len(c.args) == 0 || len(c.args)%n != 0)) {
				t.Errorf("icono %q: orden %c con %d argumentos", ic, c.op, len(c.args))
			}
		}
	}
}

func TestFilterProgs(t *testing.T) {
	mk := func(title string, mb int64) *progItem { return &progItem{title: title, size: mb << 20} }
	items := []*progItem{mk("zeta", 50), mk("Alfa", 2048), mk("beta", 0), mk("Gamma", 700)}
	names := func(xs []*progItem) string {
		var s []string
		for _, x := range xs {
			s = append(s, x.title)
		}
		return strings.Join(s, ",")
	}
	if got := names(filterProgs(items, "", 0, false)); got != "Alfa,beta,Gamma,zeta" {
		t.Errorf("por nombre: %s", got)
	}
	if got := names(filterProgs(items, "", 0, true)); got != "Alfa,Gamma,zeta,beta" {
		t.Errorf("por tamaño (desconocidos al final): %s", got)
	}
	if got := names(filterProgs(items, "", 500<<20, true)); got != "Alfa,Gamma" {
		t.Errorf("> 500 MB: %s", got)
	}
	if got := names(filterProgs(items, "gam", 100<<20, false)); got != "Gamma" {
		t.Errorf("búsqueda y tamaño: %s", got)
	}
	it := &progItem{size: 3 << 30, approx: true}
	if it.sizeText() != "≥ 3 GB" || (&progItem{sizing: true}).sizeText() != "midiendo…" || (&progItem{}).sizeText() != "—" {
		t.Errorf("sizeText: %q", it.sizeText())
	}
}
