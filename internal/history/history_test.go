package history

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReportsRoundTripAndPrune(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	for i := 0; i < 5; i++ {
		r := Report{Time: base.Add(time.Duration(i) * time.Minute), TargetID: "app", Name: "App", Action: "uninstall",
			Removed: []string{"x"}, Freed: int64(i)}
		if _, err := SaveReport(dir, r, 3); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := LoadReports(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 {
		t.Fatalf("quedan %d informes, se esperaban 3", len(rs))
	}
	if rs[0].Freed != 4 || rs[2].Freed != 2 {
		t.Fatalf("orden incorrecto: %+v", rs)
	}
	if !rs[0].Clean() {
		t.Fatal("debería estar limpio")
	}
	if rs, _ := LoadReports(filepath.Join(dir, "no-existe"), 0); len(rs) != 0 {
		t.Fatal("una carpeta que no existe no tiene informes")
	}
}

func TestParseBackupDir(t *testing.T) {
	tm, id, ok := ParseBackupDir("20261203-121314_fake-app_2")
	if !ok || id != "fake-app_2" || tm.Hour() != 12 || tm.Day() != 3 {
		t.Fatalf("%v %q %v", tm, id, ok)
	}
	for _, bad := range []string{"x_y", "20261203-121314", "20261203-121314_", "otra"} {
		if _, _, ok := ParseBackupDir(bad); ok {
			t.Fatalf("%q no debería ser válido", bad)
		}
	}
}

func TestListBackupsAndKeyName(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, files ...string) {
		d := filepath.Join(dir, name)
		os.MkdirAll(d, 0o755)
		for _, f := range files {
			os.WriteFile(filepath.Join(d, f), utf16reg(`HKEY_LOCAL_MACHINE\SOFTWARE\Fake`), 0o644)
		}
	}
	mk("20261201-100000_old", "a.reg")
	mk("20261202-100000_new", "a.reg", "b.reg", "nota.txt")
	mk("20261203-100000_vacia")
	mk("basura", "a.reg")
	bs, err := ListBackups(dir, func(id string) string {
		if id == "new" {
			return "App nueva"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 2 || bs[0].Name != "App nueva" || len(bs[0].Files) != 2 || bs[1].Name != "old" {
		t.Fatalf("%+v", bs)
	}
	if k := KeyName(bs[0].Files[0]); k != `HKEY_LOCAL_MACHINE\SOFTWARE\Fake` {
		t.Fatalf("clave %q", k)
	}
}

func utf16reg(key string) []byte {
	s := "Windows Registry Editor Version 5.00\r\n\r\n[" + key + "]\r\n\"a\"=\"b\"\r\n"
	b := []byte{0xFF, 0xFE}
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}
