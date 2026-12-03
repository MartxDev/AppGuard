package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Nombres de los archivos que publica cada versión (los crea el flujo de
// GitHub Actions .github/workflows/release.yml).
const (
	ChecksumsName = "checksums.txt"
	SignatureName = "checksums.txt.sig"
)

// ExeAssetName es el ejecutable de una arquitectura (amd64, arm64).
func ExeAssetName(arch string) string { return "appguard-" + arch + ".exe" }

// exeCandidates son los nombres aceptados para el ejecutable de arch (las
// primeras versiones publicaban el de x64 como "appguard.exe").
func exeCandidates(arch string) []string {
	c := []string{ExeAssetName(arch)}
	if arch == "amd64" {
		c = append(c, "appguard.exe")
	}
	return c
}

// checksumCandidates son los nombres aceptados para la lista de hashes.
var checksumCandidates = []string{ChecksumsName, "SHA256SUMS.txt", "SHA256SUMS", "sha256sums.txt"}

// firstAsset devuelve el primer adjunto que exista de la lista.
func (r *Release) firstAsset(names []string) (Asset, bool) {
	for _, n := range names {
		if a, ok := r.Asset(n); ok {
			return a, true
		}
	}
	return Asset{}, false
}

// Asset es un archivo adjunto a una versión.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release es una versión publicada en GitHub.
type Release struct {
	Tag        string    `json:"tag_name"`
	Name       string    `json:"name"`
	Notes      string    `json:"body"`
	URL        string    `json:"html_url"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Assets     []Asset   `json:"assets"`
}

// ParseRelease interpreta la respuesta de /releases/latest.
func ParseRelease(b []byte) (*Release, error) {
	var r Release
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("respuesta de GitHub no válida: %w", err)
	}
	if _, ok := ParseVersion(r.Tag); !ok {
		return nil, fmt.Errorf("la versión publicada %q no tiene formato vX.Y.Z", r.Tag)
	}
	if r.Draft {
		return nil, errors.New("la versión publicada es un borrador")
	}
	return &r, nil
}

// Version devuelve la versión de la etiqueta sin la "v".
func (r *Release) Version() string {
	v, _ := ParseVersion(r.Tag)
	return v.String()
}

// Asset busca un adjunto por nombre (sin distinguir mayúsculas).
func (r *Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if strings.EqualFold(a.Name, name) {
			return a, true
		}
	}
	return Asset{}, false
}

// ParseChecksums lee el formato de sha256sum ("<hex>  <archivo>" o
// "<hex> *<archivo>"). Devuelve archivo (en minúsculas) → hash en minúsculas.
func ParseChecksums(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(f) != 2 {
			continue
		}
		sum := strings.ToLower(f[0])
		if len(sum) != 64 {
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			continue
		}
		name := path.Base(strings.ReplaceAll(strings.TrimPrefix(f[1], "*"), `\`, "/"))
		out[strings.ToLower(name)] = sum
	}
	return out
}

// VerifySignature comprueba la firma ed25519 (base64) de data.
func VerifySignature(data, sig []byte, pubB64 string) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("la clave pública de actualizaciones no es válida")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("la firma de la versión no es válida")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), data, raw) {
		return errors.New("la firma de la versión no coincide: no se instalará")
	}
	return nil
}

// FirstLines recorta las notas de la versión (markdown) para mostrarlas:
// sin viñetas, títulos ni énfasis.
func FirstLines(s string, n int) string {
	var out []string
	md := strings.NewReplacer("**", "", "__", "", "`", "")
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = md.Replace(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*+#>")))
		if l == "" {
			continue
		}
		out = append(out, l)
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, "\n")
}
