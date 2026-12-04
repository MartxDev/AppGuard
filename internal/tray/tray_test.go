//go:build windows

package tray

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"appguard/internal/events"
	"appguard/internal/space"
)

// NOTIFYICONDATAW mide 976 bytes en 64 bits y 956 en 32 bits; si la
// estructura no coincide, Shell_NotifyIcon falla en silencio.
func TestNotifyIconDataSize(t *testing.T) {
	want := uintptr(976)
	if runtime.GOARCH == "386" || runtime.GOARCH == "arm" {
		want = 956
	}
	if got := unsafe.Sizeof(notifyIconData{}); got != want {
		t.Fatalf("sizeof(NOTIFYICONDATAW) = %d, want %d", got, want)
	}
}

func TestCompose(t *testing.T) {
	n := compose([]events.Event{{Kind: events.KindKill, Target: "Foo", Detail: "foo.exe", Count: 1}})
	if n.title != "Foo se ha bloqueado" {
		t.Fatal(n.title)
	}
	n = compose([]events.Event{{Kind: events.KindKill, Target: "Foo"}, {Kind: events.KindBlocked, Detail: "bar.exe"}})
	if n.title != "AppGuard ha actuado sobre 2 apps" || n.body == "" {
		t.Fatal(n)
	}
}

func TestCopyUTF16Truncates(t *testing.T) {
	var buf [8]uint16
	copyUTF16(buf[:], "abcdefghijklmnop")
	if buf[7] != 0 {
		t.Fatal("debe terminar en NUL")
	}
}

func TestLowSpaceNote(t *testing.T) {
	c := space.Volume{Root: `C:\`, Free: 3 << 30, Total: 500 << 30}
	d := space.Volume{Root: `D:\`, Free: 1 << 30, Total: 100 << 30}
	e := space.Volume{Root: `E:\`, Free: 2 << 30, Total: 200 << 30}
	if n := lowSpaceNote([]space.Volume{c}); n.title != `Queda poco espacio en C:` || n.page != "space" {
		t.Errorf("un disco: %+v", n)
	}
	n := lowSpaceNote([]space.Volume{c, d, e})
	if n.title != `Queda poco espacio en C:, D: y E:` || !strings.Contains(n.body, "D:") || !strings.Contains(n.body, "E:") {
		t.Errorf("varios discos en un aviso: %+v", n)
	}
}
