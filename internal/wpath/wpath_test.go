package wpath

import "testing"

func TestNorm(t *testing.T) {
	cases := map[string]string{
		`C:/Program Files//Foo/`: `C:\Program Files\Foo`,
		`"C:\Foo\"`:              `C:\Foo`,
		`C:`:                     `C:\`,
		`C:\`:                    `C:\`,
		`\\server\share\x\`:      `\\server\share\x`,
		``:                       ``,
	}
	for in, want := range cases {
		if got := Norm(in); got != want {
			t.Errorf("Norm(%q)=%q want %q", in, got, want)
		}
	}
}

func TestPrefixRelDir(t *testing.T) {
	if !HasPrefix(`c:\program files\foo\bar.exe`, `C:\Program Files\Foo`) {
		t.Error("HasPrefix debería ser true")
	}
	if HasPrefix(`C:\Program Files\FooBar\x.exe`, `C:\Program Files\Foo`) {
		t.Error("HasPrefix no debe confundir FooBar con Foo")
	}
	if !HasPrefix(`C:\x`, `C:\`) {
		t.Error("todo está dentro de C:\\")
	}
	if r, ok := Rel(`C:\A\B\c.txt`, `c:\a`); !ok || r != `B\c.txt` {
		t.Errorf("Rel=%q,%v", r, ok)
	}
	if d := Dir(`C:\Foo`); d != `C:\` {
		t.Errorf("Dir=%q", d)
	}
	if d := Dir(`C:\Foo\bar.exe`); d != `C:\Foo` {
		t.Errorf("Dir=%q", d)
	}
	if j := Join(`C:\`, "Foo", `bar\`); j != `C:\Foo\bar` {
		t.Errorf("Join=%q", j)
	}
	if Base(`C:\Foo\Bar.EXE`) != "Bar.EXE" || Ext(`C:\Foo\Bar.EXE`) != ".exe" {
		t.Error("Base/Ext")
	}
	if !IsAbs(`d:\x`) || IsAbs(`x\y`) || IsAbs(`\\srv\x`) {
		t.Error("IsAbs")
	}
}
