package rules

import (
	"testing"

	"appguard/internal/config"
)

func TestGlob(t *testing.T) {
	ok := [][2]string{
		{"foo*.exe", "FooUpdater.exe"},
		{"*updater*", "my-UPDATER-x.exe"},
		{`*\FakeIntrusive\*`, `C:\Program Files\FakeIntrusive\bin\fk_1.exe`},
		{"f?o.exe", "fXo.exe"},
		{"*", ""},
	}
	for _, c := range ok {
		if !Glob(c[0], c[1]) {
			t.Errorf("Glob(%q,%q) debería coincidir", c[0], c[1])
		}
	}
	bad := [][2]string{
		{"foo*.exe", "barfoo.exe"},
		{"f?o.exe", "fo.exe"},
		{`*\Fake\*`, `C:\Fake`},
	}
	for _, c := range bad {
		if Glob(c[0], c[1]) {
			t.Errorf("Glob(%q,%q) no debería coincidir", c[0], c[1])
		}
	}
}

func TestMatch(t *testing.T) {
	p := Static{Name: "FooSvc.exe", Path: `C:\Program Files\Foo\FooSvc.exe`, Comp: "Foo Corp.", Prod: "Foo Suite", Cmd: `"C:\Program Files\Foo\FooSvc.exe" --bg`}
	cases := []struct {
		r    config.ProcessRule
		want bool
	}{
		{config.ProcessRule{Name: "foosvc"}, true},
		{config.ProcessRule{Name: "foosvc.exe"}, true},
		{config.ProcessRule{Name: "foo"}, false},
		{config.ProcessRule{Path: `C:\Program Files\Foo`}, true},
		{config.ProcessRule{Path: `C:\Program Files\Fo`}, false},
		{config.ProcessRule{Path: `*\foo\*`}, true},
		{config.ProcessRule{Company: "foo corp"}, true},
		{config.ProcessRule{Company: "bar"}, false},
		{config.ProcessRule{Name: "foo*", CmdlineContains: "--bg"}, true},
		{config.ProcessRule{Name: "foo*", CmdlineContains: "--fg"}, false},
		{config.ProcessRule{}, false},
	}
	for _, c := range cases {
		if got := Match(c.r, p); got != c.want {
			t.Errorf("Match(%v)=%v want %v", c.r, got, c.want)
		}
	}
}
