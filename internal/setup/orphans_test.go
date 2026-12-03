//go:build windows

package setup

import "testing"

func TestIsUICmdline(t *testing.T) {
	cases := map[string]bool{
		`"C:\Program Files\AppGuard\appguard.exe"`:                 true,
		`"C:\Program Files\AppGuard\appguard.exe" ui --fresh`:      true,
		`appguard.exe --page settings`:                             true,
		`"C:\Program Files\AppGuard\appguard.exe" tray`:            false,
		`"C:\Program Files\AppGuard\appguard.exe" run`:             false,
		`appguard.exe setup`:                                       true,
		`appguard.exe setup --quiet --update`:                      false,
		`appguard.exe uninstall-app --quiet`:                       false,
		`"C:\Program Files\AppGuard\appguard.exe" blocked foo.exe`: false,
	}
	for cl, want := range cases {
		if got := isUICmdline(cl); got != want {
			t.Errorf("%s: %v, quería %v", cl, got, want)
		}
	}
}
