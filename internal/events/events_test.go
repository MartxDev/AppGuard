package events

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterTailerRotation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "logs", "events.jsonl")
	w := NewWriter(p, 300)
	tl := NewTailer(p, true)
	if l, err := tl.Poll(); err != nil || len(l) != 0 {
		t.Fatalf("sin archivo: %v %v", l, err)
	}
	for i := 0; i < 2; i++ {
		if err := w.Append(Event{Kind: KindKill, Target: "Foo", Detail: "foo.exe", Count: 1}); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := tl.Poll()
	if err != nil || len(lines) != 2 {
		t.Fatalf("Poll: %d %v", len(lines), err)
	}
	e, ok := Parse(lines[0])
	if !ok || e.Kind != KindKill || e.Target != "Foo" || e.Time.IsZero() {
		t.Fatalf("Parse: %+v", e)
	}
	// Forzar rotación: el archivo nuevo es más pequeño que el desplazamiento.
	for i := 0; i < 3; i++ {
		_ = w.Append(Event{Kind: KindRemoved, Target: "Bar", Detail: strings.Repeat("x", 40)})
	}
	if _, err := os.Stat(p + ".1"); err != nil {
		t.Fatal("no rotó")
	}
	lines, _ = tl.Poll()
	if len(lines) == 0 {
		t.Fatal("tras rotar debe leer las líneas nuevas")
	}
	// Solo se conservan el archivo actual y el .1: lo más antiguo se pierde.
	got := Recent(p, 100)
	if len(got) < 2 || got[len(got)-1].Target != "Bar" {
		t.Fatalf("Recent: %+v", got)
	}
	if got := Recent(p, 1); len(got) != 1 {
		t.Fatalf("Recent(1): %d", len(got))
	}
}

func TestTailerPartialLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	tl := NewTailer(p, false)
	_ = os.WriteFile(p, []byte("uno\ndo"), 0o644)
	l, _ := tl.Poll()
	if len(l) != 1 || l[0] != "uno" {
		t.Fatalf("%q", l)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("s\r\ntres\n")
	f.Close()
	l, _ = tl.Poll()
	if len(l) != 2 || l[0] != "dos" || l[1] != "tres" {
		t.Fatalf("%q", l)
	}
}

func TestParseBlocked(t *testing.T) {
	e, ok := ParseBlocked(`2024-05-01 10:00:00 bloqueado C:\Program Files\Foo App\foo.exe --tray (usuario PC\ana)`)
	if !ok || e.Detail != "foo.exe" || e.Kind != KindBlocked || e.Time.Hour() != 10 {
		t.Fatalf("%+v %v", e, ok)
	}
	e, ok = ParseBlocked(`2024-05-01 10:00:00 bloqueado "C:\A B\bar.exe" x (usuario PC\ana)`)
	if !ok || e.Detail != "bar.exe" {
		t.Fatalf("%+v", e)
	}
	if _, ok := ParseBlocked("basura"); ok {
		t.Fatal("basura")
	}
}

func TestBatcher(t *testing.T) {
	b := NewBatcher(time.Second, 30*time.Second)
	t0 := time.Now()
	b.Add(Event{Kind: KindKill, TargetID: "foo", Target: "Foo", Detail: "a.exe"}, t0)
	b.Add(Event{Kind: KindKill, TargetID: "foo", Target: "Foo", Detail: "b.exe, a.exe", Count: 2}, t0.Add(300*time.Millisecond))
	if len(b.Due(t0.Add(500*time.Millisecond))) != 0 {
		t.Fatal("aún dentro de la espera")
	}
	d := b.Due(t0.Add(1100 * time.Millisecond))
	if len(d) != 1 || d[0].Count != 3 || d[0].Detail != "a.exe, b.exe" {
		t.Fatalf("primer aviso: %+v", d)
	}
	// Ráfaga posterior: se acumula hasta que pasa el enfriamiento.
	b.Add(Event{Kind: KindKill, TargetID: "foo", Target: "Foo", Detail: "a.exe"}, t0.Add(5*time.Second))
	if len(b.Due(t0.Add(10*time.Second))) != 0 || !b.Pending() {
		t.Fatal("debe esperar al enfriamiento")
	}
	if d := b.Due(t0.Add(32 * time.Second)); len(d) != 1 {
		t.Fatalf("tras enfriamiento: %+v", d)
	}
	// Otra app no se ve afectada por el enfriamiento de la primera.
	b.Add(Event{Kind: KindKill, TargetID: "bar", Target: "Bar"}, t0.Add(33*time.Second))
	if d := b.Due(t0.Add(35 * time.Second)); len(d) != 1 {
		t.Fatalf("otra app: %+v", d)
	}
}

func TestTexts(t *testing.T) {
	e := Event{Kind: KindKill, Target: "Foo", Detail: "a.exe, b.exe", Count: 2}
	if e.Title() != "Foo se ha bloqueado" || !strings.Contains(e.Body(), "2 procesos") {
		t.Fatal(e.Title(), e.Body())
	}
	e = Event{Kind: KindBlocked, Target: "Foo", Detail: "foo.exe"}
	if !strings.Contains(e.Body(), "Foo (foo.exe)") {
		t.Fatal(e.Body())
	}
}

func TestParseBOM(t *testing.T) {
	if _, ok := Parse("\ufeff{\"k\":\"kill\",\"target\":\"Foo\"}"); !ok {
		t.Fatal("una línea con BOM debe leerse")
	}
}
