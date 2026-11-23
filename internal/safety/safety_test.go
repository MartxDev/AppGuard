package safety

import (
	"testing"

	"appguard/internal/config"
)

func roots() Roots {
	r := DefaultRoots()
	r.Profiles = []string{`C:\Users\ana`}
	return r
}

func TestCheckDeletePath(t *testing.T) {
	r := roots()
	ok := []string{
		`C:\Program Files\FooApp`,
		`C:\Program Files (x86)\Foo Corp\Foo`,
		`C:\ProgramData\FooApp`,
		`C:\Users\ana\AppData\Local\FooApp`,
		`C:\Users\ana\AppData\Local\Programs\FooApp`,
		`C:\Users\ana\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\FooApp`,
		`C:\Users\ana\AppData\Local\Microsoft\Teams`,
		`C:\FooApp`,
		`C:\Users\ana\AppData\Local\foo.exe`,
	}
	for _, p := range ok {
		if err := CheckDeletePath(p, r); err != nil {
			t.Errorf("%q debería permitirse: %v", p, err)
		}
	}
	bad := []string{
		`C:\`, `C:\Windows`, `C:\Windows\System32\foo`, `C:\Program Files`,
		`C:\Program Files\Common Files`, `C:\ProgramData`, `C:\Users`, `C:\Users\ana`,
		`C:\Users\ana\AppData`, `C:\Users\ana\AppData\Local`, `C:\Users\ana\Desktop`,
		`C:\Program Files\WindowsApps\x`, `C:\Program Files\Windows Defender`,
		`C:\ProgramData\Microsoft\Windows Defender`, `C:\ProgramData\Microsoft\Windows\Start Menu\Programs`,
		`C:\Users\ana\AppData\Roaming\Microsoft\Windows\Recent`, `C:\Program Files\AppGuard`,
		`C:\ProgramData\AppGuard\config.json`, `relative\path`, `C:\Users\ana\AppData\Local\Microsoft\Windows\x`,
		`C:\Program Files\Common Files\microsoft shared\x`,
	}
	for _, p := range bad {
		if err := CheckDeletePath(p, r); err == nil {
			t.Errorf("%q debería rechazarse", p)
		}
	}
}

func TestValidateRule(t *testing.T) {
	r := roots()
	ok := []config.ProcessRule{
		{Name: "fooupdater.exe"},
		{Name: "foo*.exe"},
		{Path: `*\FakeIntrusive\*`},
		{Path: `C:\Program Files\FooApp\*`},
		{Name: "rundll32.exe", CmdlineContains: `\FooApp\`},
		{Company: "Foo Corp"},
		{Name: "svchost.exe", Path: `C:\Users\*\AppData\Roaming\evilsvc\*`},
	}
	for _, rule := range ok {
		if err := ValidateRule(rule, r); err != nil {
			t.Errorf("%v debería ser válida: %v", rule, err)
		}
	}
	bad := []config.ProcessRule{
		{},
		{Name: "svchost.exe"},
		{Name: "explorer.exe"},
		{Name: "*.exe"},
		{Name: "s*"},
		{Name: "rundll32.exe"},
		{Name: "*32.exe"},
		{Path: `C:\Program Files\*`},
		{Path: `*\System32\*`},
		{Path: `C:\Windows\Foo\*`},
		{Company: "Microsoft Corporation"},
		{Product: "Windows"},
		{Name: "appguard.exe"},
		{CmdlineContains: "x"},
		{Name: "set*"},
	}
	for _, rule := range bad {
		if err := ValidateRule(rule, r); err == nil {
			t.Errorf("%v debería rechazarse", rule)
		}
	}
}

func TestCheckDeleteKey(t *testing.T) {
	ok := []string{
		`HKLM\SOFTWARE\FooCorp`,
		`HKLM\SOFTWARE\WOW6432Node\FooCorp\Foo`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{12345678-ABCD-EF01-2345-6789ABCDEF01}`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\foo.exe`,
		`HKLM\SOFTWARE\Classes\Installer\Products\87654321DCBA10FE32547698BADCFE10`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Installer\UserData\S-1-5-18\Products\87654321DCBA10FE32547698BADCFE10`,
		`HKLM\SYSTEM\CurrentControlSet\Services\FooSvc`,
		`HKU\S-1-5-21-1-2-3-1001\Software\FooCorp`,
		`HKCU\Software\FooCorp\Foo`,
		`HKLM\SOFTWARE\Microsoft\OneDrive`,
		`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\foo.exe`,
	}
	for _, k := range ok {
		if err := CheckDeleteKey(k); err != nil {
			t.Errorf("%q debería permitirse: %v", k, err)
		}
	}
	bad := []string{
		`HKLM`, `HKLM\SOFTWARE`, `HKLM\SOFTWARE\Microsoft`, `HKLM\SOFTWARE\Microsoft\Windows`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`,
		`HKLM\SOFTWARE\Microsoft\Cryptography`, `HKLM\SOFTWARE\Classes\CLSID\{x}`,
		`HKLM\SOFTWARE\Policies\Foo`, `HKLM\SYSTEM\CurrentControlSet\Control`,
		`HKLM\SYSTEM\CurrentControlSet\Services\WinDefend`, `HKLM\SAM\x`,
		`HKU\S-1-5-21-1\Control Panel`, `HKCU\Software`, `HKCU\Software\Microsoft`,
		`HKLM\SOFTWARE\WOW6432Node`, `HKXX\foo`,
	}
	for _, k := range bad {
		if err := CheckDeleteKey(k); err == nil {
			t.Errorf("%q debería rechazarse", k)
		}
	}
}

func TestMisc(t *testing.T) {
	if CanBlockExe("fooupdater.exe") != nil {
		t.Error("fooupdater.exe se puede bloquear")
	}
	for _, n := range []string{"svchost.exe", "setup.exe", "a.exe", "foo.dll", `C:\x\foo.exe`} {
		if CanBlockExe(n) == nil {
			t.Errorf("%q no debería poder bloquearse", n)
		}
	}
	if CheckTask(`\Microsoft\Windows\Defrag\ScheduledDefrag`) == nil || CheckTask(`\FooUpdate`) != nil {
		t.Error("CheckTask")
	}
	if CheckAppx("Microsoft.WindowsStore") == nil || CheckAppx("king.com.CandyCrushSaga") != nil {
		t.Error("CheckAppx")
	}
	r := roots()
	if CheckService("FooSvc", `"C:\Program Files\Foo\svc.exe"`, r) != nil {
		t.Error("FooSvc debería permitirse")
	}
	if CheckService("FooDrv", `\SystemRoot\System32\drivers\foo.sys`, r) != nil {
		t.Error("driver en drivers debería permitirse")
	}
	if CheckService("X", `C:\Windows\system32\svchost.exe -k netsvcs`, r) == nil {
		t.Error("svchost no debería permitirse")
	}
	if !IsRunKey(`HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`) || IsRunKey(`HKLM\SOFTWARE\Foo`) {
		t.Error("IsRunKey")
	}
}

func TestSharedComponentsNotBlocked(t *testing.T) {
	for _, n := range []string{"crashpad_handler.exe", "notification_helper.exe", "vc_redist.x64.exe", "Update.exe"} {
		if CanBlockExe(n) == nil {
			t.Errorf("%q no debería bloquearse por nombre", n)
		}
	}
}
