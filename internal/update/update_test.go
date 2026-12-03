package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"v1.2.4", "v1.2.3", 1},
		{"v1.10.0", "v1.9.9", 1},
		{"v2.0.0", "v1.99.99", 1},
		{"v1.0.0-rc.1", "v1.0.0", -1},
		{"v1.0.0-rc.2", "v1.0.0-rc.10", -1},
		{"v1.0.0-alpha", "v1.0.0-beta", -1},
		{"v0.1.0-9-g1251f59", "v0.1.0", 1},
		{"v0.1.0-9-g1251f59-dirty", "v0.1.1", -1},
	}
	for _, c := range cases {
		a, ok1 := ParseVersion(c.a)
		b, ok2 := ParseVersion(c.b)
		if !ok1 || !ok2 {
			t.Fatalf("no se pudo leer %q o %q", c.a, c.b)
		}
		if got := Compare(a, b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, quiero %d", c.a, c.b, got, c.want)
		}
	}
	for _, bad := range []string{"", "dev", "1.2", "v1.2.x", "latest"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("%q no debería ser una versión", bad)
		}
	}
}

func TestNewerAndDev(t *testing.T) {
	if !Newer("v1.1.0", "1.0.0") || Newer("v1.0.0", "1.0.0") || Newer("v0.9.0", "1.0.0") {
		t.Fatal("Newer con versiones normales")
	}
	if !Newer("v0.1.0", "dev") {
		t.Fatal("una compilación sin versión debe poder actualizarse")
	}
	if Newer("v0.1.0", "v0.1.0-3-gabc") {
		t.Fatal("una compilación posterior a la etiqueta no debe 'actualizarse' a ella")
	}
	for _, d := range []string{"dev", "v1.0.0-2-gabc", "v1.0.0-dirty", "1.0.0-rc.1-dirty"} {
		if !IsDev(d) {
			t.Errorf("%q debería ser de desarrollo", d)
		}
	}
	if IsDev("v1.0.0") || IsDev("1.2.0-rc.1") {
		t.Error("una versión publicada no es de desarrollo")
	}
}

func TestParseChecksums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	m := ParseChecksums([]byte(h + "  appguard-amd64.exe\r\n" + strings.ToUpper(h) + " *dist/AppGuard-ARM64.exe\nbasura\n123 corto.exe\n"))
	if m["appguard-amd64.exe"] != h || m["appguard-arm64.exe"] != h || len(m) != 2 {
		t.Fatalf("checksums: %v", m)
	}
}

func TestSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	data := []byte("checksums")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
	pk := base64.StdEncoding.EncodeToString(pub)
	if err := VerifySignature(data, []byte(sig), pk); err != nil {
		t.Fatal(err)
	}
	if VerifySignature([]byte("otra cosa"), []byte(sig), pk) == nil {
		t.Fatal("una firma de otros datos no debe valer")
	}
	if VerifySignature(data, []byte("xx"), pk) == nil {
		t.Fatal("una firma corrupta no debe valer")
	}
}

// fakeGitHub sirve /releases/latest y los adjuntos por HTTPS.
type fakeGitHub struct {
	srv      *httptest.Server
	exe      []byte
	sums     string
	sig      string
	status   int
	assetsOK bool
}

func newFakeGitHub(t *testing.T, tag string) *fakeGitHub {
	f := &fakeGitHub{exe: append([]byte("MZ"), make([]byte, 5000)...), status: 200, assetsOK: true}
	sum := sha256.Sum256(f.exe)
	f.sums = hex.EncodeToString(sum[:]) + "  appguard-amd64.exe\n"
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "https://" + r.Host
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			if f.status != 200 {
				w.WriteHeader(f.status)
				return
			}
			rel := Release{Tag: tag, Name: "AppGuard " + tag, Notes: "- Cosas nuevas\n- Arreglos", URL: base + "/rel"}
			if f.assetsOK {
				rel.Assets = []Asset{
					{Name: "appguard-amd64.exe", URL: base + "/dl/exe", Size: int64(len(f.exe))},
					{Name: ChecksumsName, URL: base + "/dl/sums"},
				}
				if f.sig != "" {
					rel.Assets = append(rel.Assets, Asset{Name: SignatureName, URL: base + "/dl/sig"})
				}
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/dl/exe":
			// GitHub redirige a otro dominio para la descarga.
			http.Redirect(w, r, base+"/storage/exe", http.StatusFound)
		case "/storage/exe":
			_, _ = w.Write(f.exe)
		case "/dl/sums":
			_, _ = w.Write([]byte(f.sums))
		case "/dl/sig":
			_, _ = w.Write([]byte(f.sig))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) client() *Client {
	c := NewClient()
	c.Repo, c.API = "o/r", f.srv.URL
	tr := f.srv.Client().Transport
	c.HTTP.Transport = tr
	return c
}

func TestCheckAndDownload(t *testing.T) {
	SetCurrent("1.0.0")
	defer SetCurrent("dev")
	f := newFakeGitHub(t, "v1.1.0")
	c := f.client()
	dir := t.TempDir()
	stPath := filepath.Join(dir, "update.json")

	st, rel, err := c.Check(context.Background(), stPath)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.Latest != "1.1.0" || rel == nil || !strings.Contains(st.Notes, "Arreglos") {
		t.Fatalf("estado: %+v", st)
	}
	if got := LoadStatus(stPath); got.Latest != "1.1.0" {
		t.Fatalf("no se guardó el estado: %+v", got)
	}
	var last int64
	p, err := c.Download(context.Background(), rel, "amd64", dir, func(done, total int64) { last = done })
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(f.exe) || last != int64(len(f.exe)) {
		t.Fatalf("descarga incorrecta (%d bytes, progreso %d)", len(b), last)
	}
	// Una segunda descarga reutiliza el archivo ya verificado.
	if p2, err := c.Download(context.Background(), rel, "amd64", dir, nil); err != nil || p2 != p {
		t.Fatalf("reutilizar: %v %s", err, p2)
	}
	if _, err := c.Download(context.Background(), rel, "arm64", dir, nil); err == nil {
		t.Fatal("no hay ejecutable para arm64: debe fallar")
	}
}

func TestDownloadRejectsTampering(t *testing.T) {
	SetCurrent("1.0.0")
	defer SetCurrent("dev")
	f := newFakeGitHub(t, "v1.1.0")
	c := f.client()
	_, rel, err := c.Check(context.Background(), filepath.Join(t.TempDir(), "u.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.exe[100] = 1 // el ejecutable no coincide con checksums.txt
	dir := t.TempDir()
	if _, err := c.Download(context.Background(), rel, "amd64", dir, nil); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("debía rechazar un ejecutable alterado: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("no deben quedar restos de la descarga: %v", ents)
	}
}

func TestSignedReleases(t *testing.T) {
	SetCurrent("1.0.0")
	defer SetCurrent("dev")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	f := newFakeGitHub(t, "v1.1.0")
	c := f.client()
	c.PublicKey = base64.StdEncoding.EncodeToString(pub)

	_, rel, _ := c.Check(context.Background(), filepath.Join(t.TempDir(), "u.json"))
	if _, err := c.Download(context.Background(), rel, "amd64", t.TempDir(), nil); err == nil {
		t.Fatal("sin firma no debe instalarse si hay clave pública")
	}
	f.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(f.sums)))
	_, rel, _ = c.Check(context.Background(), filepath.Join(t.TempDir(), "u.json"))
	if _, err := c.Download(context.Background(), rel, "amd64", t.TempDir(), nil); err != nil {
		t.Fatalf("con firma válida debe descargar: %v", err)
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	f.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(other, []byte(f.sums)))
	_, rel, _ = c.Check(context.Background(), filepath.Join(t.TempDir(), "u.json"))
	if _, err := c.Download(context.Background(), rel, "amd64", t.TempDir(), nil); err == nil {
		t.Fatal("una firma de otra clave no debe valer")
	}
}

func TestCheckErrors(t *testing.T) {
	SetCurrent("1.0.0")
	defer SetCurrent("dev")
	f := newFakeGitHub(t, "v1.0.0")
	c := f.client()
	p := filepath.Join(t.TempDir(), "u.json")
	st, _, err := c.Check(context.Background(), p)
	if err != nil || st.Available {
		t.Fatalf("misma versión: no hay actualización (%v, %+v)", err, st)
	}
	f.status = 404
	if _, _, err := c.Check(context.Background(), p); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("404: %v", err)
	}
	f.status = 403
	if _, _, err := c.Check(context.Background(), p); err == nil || !strings.Contains(err.Error(), "limitado") {
		t.Fatalf("403: %v", err)
	}
	c.API = "http://inseguro.invalid"
	if _, _, err := c.Check(context.Background(), p); err == nil {
		t.Fatal("http sin TLS debe rechazarse")
	}
	_ = fmt.Sprint()
}

// TestLiveGitHub descarga y verifica de verdad la última versión del
// repositorio (sin instalar nada). Solo con APPGUARD_LIVE_GITHUB=1.
func TestLiveGitHub(t *testing.T) {
	if os.Getenv("APPGUARD_LIVE_GITHUB") == "" {
		t.Skip("define APPGUARD_LIVE_GITHUB=1 para probar contra GitHub")
	}
	SetCurrent("0.0.1")
	defer SetCurrent("dev")
	c := NewClient()
	c.Prerelease = true
	st, rel, err := c.Check(context.Background(), filepath.Join(t.TempDir(), "u.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("última versión: %s (disponible=%v)", st.Latest, st.Available)
	p, err := c.Download(context.Background(), rel, "amd64", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	t.Logf("descargado y verificado: %s (%d bytes)", filepath.Base(p), fi.Size())
}

func TestFirstLines(t *testing.T) {
	got := FirstLines("## Novedades\r\n\n- **Tamaño** de cada programa\n* Arreglos en `setup`\n- Tercera\n", 3)
	if got != "Novedades\nTamaño de cada programa\nArreglos en setup" {
		t.Fatalf("FirstLines: %q", got)
	}
}
