package inventory

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirSize(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "x.bin"), make([]byte, 1000), 0o644))
	must(os.WriteFile(filepath.Join(dir, "a", "b", "y.bin"), make([]byte, 2500), 0o644))
	n, err := DirSize(dir, 1000, time.Minute)
	if err != nil || n != 3500 {
		t.Fatalf("DirSize = %d, %v", n, err)
	}
	if n, err := DirSize(`"`+dir+`"`, 1, time.Minute); err != ErrSizeLimit || n == 0 {
		t.Fatalf("con límite: %d, %v", n, err)
	}
	if _, err := DirSize(filepath.Join(dir, "no"), 10, time.Minute); err == nil {
		t.Fatal("una carpeta inexistente debe dar error")
	}
}

func TestHumanSize(t *testing.T) {
	for _, c := range []struct {
		n    int64
		want string
	}{{0, "0 B"}, {900, "900 B"}, {1536, "2 KB"}, {5 << 20, "5 MB"}, {1572864, "1,5 MB"}, {300 << 20, "300 MB"}, {3 << 30, "3 GB"}, {1288490188, "1,2 GB"}} {
		if got := HumanSize(c.n); got != c.want {
			t.Errorf("HumanSize(%d) = %q, quiero %q", c.n, got, c.want)
		}
	}
}
