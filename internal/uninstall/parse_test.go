package uninstall

import (
	"strings"
	"testing"

	"appguard/internal/config"
)

func TestSplitCommandLine(t *testing.T) {
	cases := []struct{ in, exe, args string }{
		{`"C:\Program Files\Foo\unins000.exe" /LOG`, `C:\Program Files\Foo\unins000.exe`, `/LOG`},
		{`C:\Program Files\Foo\uninst.exe /x y`, `C:\Program Files\Foo\uninst.exe`, `/x y`},
		{`MsiExec.exe /X{12345678-ABCD-EF01-2345-6789ABCDEF01}`, `MsiExec.exe`, `/X{12345678-ABCD-EF01-2345-6789ABCDEF01}`},
		{`C:\a.exe.dir\b.exe`, `C:\a.exe.dir\b.exe`, ``},
		{`rundll32 foo.dll,Uninstall`, `rundll32`, `foo.dll,Uninstall`},
	}
	for _, c := range cases {
		exe, args := SplitCommandLine(c.in)
		if exe != c.exe || args != c.args {
			t.Errorf("SplitCommandLine(%q)=(%q,%q) want (%q,%q)", c.in, exe, args, c.exe, c.args)
		}
	}
}

func TestPackGUID(t *testing.T) {
	got, err := PackGUID("{12345678-ABCD-EF01-2345-6789ABCDEF01}")
	if err != nil || got != "87654321DCBA10FE32547698BADCFE10" {
		t.Fatalf("PackGUID=%q,%v", got, err)
	}
	if _, err := PackGUID("nope"); err == nil {
		t.Error("debería fallar")
	}
}

func TestSilentCommand(t *testing.T) {
	g := "{12345678-ABCD-EF01-2345-6789ABCDEF01}"
	cases := []struct {
		e        config.UninstallEntry
		typ      InstallerType
		contains string
	}{
		{config.UninstallEntry{UninstallString: "MsiExec.exe /I" + g}, TypeMSI, "msiexec.exe /x " + g + " /qn"},
		{config.UninstallEntry{Key: `HKLM\x\Uninstall\` + g, WindowsInstaller: true, UninstallString: "MsiExec.exe /X" + g}, TypeMSI, "/qn"},
		{config.UninstallEntry{UninstallString: `"C:\Program Files\Foo\unins000.exe"`}, TypeInno, "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART"},
		{config.UninstallEntry{UninstallString: `C:\Program Files\Foo\uninst.exe`}, TypeNSIS, `"C:\Program Files\Foo\uninst.exe" /S`},
		{config.UninstallEntry{UninstallString: `C:\Users\a\AppData\Local\Foo\Update.exe --uninstall`}, TypeSquirrel, "--uninstall -s"},
		{config.UninstallEntry{UninstallString: `"C:\ProgramData\Package Cache\{x}\setup.exe" /uninstall`}, TypeBurn, "/uninstall /quiet /norestart"},
		{config.UninstallEntry{UninstallString: `"C:\Foo\remove.exe"`}, TypeUnknown, `"C:\Foo\remove.exe" /S`},
		{config.UninstallEntry{UninstallString: "x", QuietUninstallString: `"C:\Foo\u.exe" /quiet`}, TypeQuiet, `"C:\Foo\u.exe" /quiet`},
	}
	for _, c := range cases {
		cmd, typ, err := SilentCommand(c.e, "")
		if err != nil || typ != c.typ || !strings.Contains(cmd, c.contains) {
			t.Errorf("SilentCommand(%+v)=(%q,%v,%v) want type %v containing %q", c.e, cmd, typ, err, c.typ, c.contains)
		}
	}
	if _, _, err := SilentCommand(config.UninstallEntry{WindowsInstaller: true, UninstallString: "MsiExec.exe"}, ""); err == nil {
		t.Error("MSI sin código debería fallar")
	}
}

func TestShortcutReferences(t *testing.T) {
	data := append([]byte("xx"), utf16le(`C:\Program Files\FooApp\foo.exe`)...)
	if !ShortcutReferences(data, []string{`c:\program files\fooapp`}) {
		t.Error("debería encontrar la ruta UTF-16")
	}
	if !ShortcutReferences([]byte(`..C:\PROGRAM FILES\FOOAPP\x`), []string{`C:\Program Files\FooApp`}) {
		t.Error("debería encontrar la ruta ANSI")
	}
	if ShortcutReferences(data, []string{`C:\Program Files\Other`}) {
		t.Error("no debería coincidir")
	}
}
