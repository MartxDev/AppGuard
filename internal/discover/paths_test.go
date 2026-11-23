package discover

import "testing"

var profs = []string{`C:\Users\ana`, `C:\Users\luis`}

func cont() []string {
	return Containers(`C:\`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData`, profs)
}

func TestInferInstallDir(t *testing.T) {
	cases := []struct{ exe, company, product, want string }{
		{`C:\Program Files\FooApp\bin\foo.exe`, "", "", `C:\Program Files\FooApp`},
		{`C:\Users\ana\AppData\Local\Programs\Foo\foo.exe`, "", "", `C:\Users\ana\AppData\Local\Programs\Foo`},
		{`C:\Users\ana\AppData\Local\Foo\app-1.2\foo.exe`, "", "", `C:\Users\ana\AppData\Local\Foo`},
		{`C:\Program Files\FooCorp\FooApp\foo.exe`, "FooCorp Inc.", "FooApp", `C:\Program Files\FooCorp\FooApp`},
		{`C:\Program Files\Spotify\Helper\x.exe`, "Spotify Ltd", "Spotify", `C:\Program Files\Spotify`},
		{`C:\Program Files\FooCorp\bin\foo.exe`, "FooCorp Inc.", "FooApp", `C:\Program Files\FooCorp`},
		{`C:\Users\ana\AppData\Local\foo.exe`, "", "", ``},
		{`C:\Tools\Foo\foo.exe`, "", "", `C:\Tools`},
		{`D:\Juegos\x\y.exe`, "", "", `D:\Juegos\x`},
	}
	for _, c := range cases {
		if got := InferInstallDir(c.exe, c.company, c.product, cont()); got != c.want {
			t.Errorf("InferInstallDir(%q)=%q want %q", c.exe, got, c.want)
		}
	}
}

func TestProfilePaths(t *testing.T) {
	if g := GeneralizeProfilePath(`C:\Users\ana\AppData\Local\Foo`, profs); g != `%LOCALAPPDATA%\Foo` {
		t.Errorf("Generalize=%q", g)
	}
	if g := GeneralizeProfilePath(`C:\Users\luis\AppData\Roaming\Foo\x`, profs); g != `%APPDATA%\Foo\x` {
		t.Errorf("Generalize=%q", g)
	}
	if g := GeneralizeProfilePath(`C:\Users\ana\.foo`, profs); g != `%USERPROFILE%\.foo` {
		t.Errorf("Generalize=%q", g)
	}
	if g := GeneralizeProfilePath(`C:\Program Files\Foo`, profs); g != `C:\Program Files\Foo` {
		t.Errorf("Generalize=%q", g)
	}
	exp := ExpandProfilePath(`%LOCALAPPDATA%\Foo`, profs)
	if len(exp) != 2 || exp[0] != `C:\Users\ana\AppData\Local\Foo` || exp[1] != `C:\Users\luis\AppData\Local\Foo` {
		t.Errorf("Expand=%v", exp)
	}
	if p := RulePatternForDir(`C:\Users\ana\AppData\Local\Foo`, `C:\Users`, profs); p != `C:\Users\*\AppData\Local\Foo\*` {
		t.Errorf("RulePattern=%q", p)
	}
	if p := RulePatternForDir(`%APPDATA%\Foo`, `C:\Users`, profs); p != `C:\Users\*\AppData\Roaming\Foo\*` {
		t.Errorf("RulePattern=%q", p)
	}
	if p := RulePatternForDir(`C:\Program Files\Foo`, `C:\Users`, profs); p != `C:\Program Files\Foo\*` {
		t.Errorf("RulePattern=%q", p)
	}
}

func TestNames(t *testing.T) {
	if n := CommonName("FooApp 2.3.1 (x64)"); n != "FooApp" {
		t.Errorf("CommonName=%q", n)
	}
	if n := CommonName("Foo Bar v12"); n != "Foo Bar" {
		t.Errorf("CommonName=%q", n)
	}
	if !MatchesDisplayName("Foo*", "FooApp 2.0") || MatchesDisplayName("Foo", "FooApp") || !MatchesDisplayName("fooapp", "FooApp ") {
		t.Error("MatchesDisplayName")
	}
}
