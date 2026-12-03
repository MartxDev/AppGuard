package uninstall

import "testing"

func TestFirewallRuleApp(t *testing.T) {
	cases := map[string]string{
		`v2.30|Action=Allow|Active=TRUE|Dir=In|Protocol=6|App=C:\Program Files\Foo\foo.exe|Name=Foo|`: `C:\Program Files\Foo\foo.exe`,
		`v2.30|Action=Block|Dir=Out|app=%ProgramFiles%\Bar\bar.exe|`:                                 `%ProgramFiles%\Bar\bar.exe`,
		`v2.30|Action=Allow|Dir=In|Svc=Dnscache|Name=@FirewallAPI.dll,-1|`:                            ``,
		``: ``,
	}
	for in, want := range cases {
		if got := FirewallRuleApp(in); got != want {
			t.Errorf("FirewallRuleApp(%q) = %q, want %q", in, got, want)
		}
	}
}
