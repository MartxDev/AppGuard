package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoRelease: el repositorio no tiene versiones publicadas que cuenten
// (sin preliminares, solo las estables), o no es público: GitHub responde
// igual, 404, sin autenticación.
var ErrNoRelease = errors.New("no hay ninguna versión publicada en GitHub")

const (
	maxAPIBody  = 2 << 20   // respuesta de la API
	maxSmall    = 64 << 10  // checksums.txt y la firma
	maxExe      = 256 << 20 // ejecutable
	userAgent   = "AppGuard-Updater"
	defaultAPI  = "https://api.github.com"
	httpTimeout = 10 * time.Minute
)

// Progress informa del avance de una descarga.
type Progress func(done, total int64)

// Client habla con la API de GitHub. El valor cero no sirve: usa NewClient.
type Client struct {
	Repo      string
	API       string
	PublicKey string
	// Prerelease incluye las versiones preliminares (si no, solo las estables).
	Prerelease bool
	HTTP       *http.Client
}

// NewClient usa el repositorio y la clave configurados al compilar.
func NewClient() *Client {
	return &Client{Repo: Repo, API: defaultAPI, PublicKey: PublicKey, HTTP: &http.Client{
		Timeout: httpTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("demasiadas redirecciones")
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirección insegura (no es https)")
			}
			return nil
		},
	}}
}

func (c *Client) get(ctx context.Context, url string, accept string) (*http.Response, error) {
	if !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("dirección no segura: %s", url)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sin conexión con GitHub: %w", err)
	}
	return resp, nil
}

// fetch descarga un archivo pequeño entero.
func (c *Client) fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	resp, err := c.get(ctx, url, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub respondió %s al descargar %s", resp.Status, filepath.Base(url))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s es demasiado grande", filepath.Base(url))
	}
	return b, nil
}

// Latest devuelve la última versión publicada (sin borradores ni
// prelanzamientos: así lo hace /releases/latest).
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	if !strings.Contains(c.Repo, "/") {
		return nil, errors.New("no hay repositorio de actualizaciones configurado")
	}
	base := strings.TrimRight(c.API, "/") + "/repos/" + c.Repo + "/releases"
	if !c.Prerelease {
		body, err := c.api(ctx, base+"/latest")
		if err != nil {
			return nil, err
		}
		return ParseRelease(body)
	}
	// Con preliminares: la versión más alta de las últimas publicadas.
	body, err := c.api(ctx, base+"?per_page=20")
	if err != nil {
		return nil, err
	}
	var list []Release
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("respuesta de GitHub no válida: %w", err)
	}
	var best *Release
	var bestV Version
	for i := range list {
		r := &list[i]
		v, ok := ParseVersion(r.Tag)
		if !ok || r.Draft {
			continue
		}
		if best == nil || Compare(v, bestV) > 0 {
			best, bestV = r, v
		}
	}
	if best == nil {
		return nil, ErrNoRelease
	}
	return best, nil
}

// api hace una consulta a la API y traduce los errores habituales.
func (c *Client) api(ctx context.Context, url string) ([]byte, error) {
	resp, err := c.get(ctx, url, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return body, nil
	case http.StatusNotFound:
		return nil, ErrNoRelease
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, errors.New("GitHub ha limitado las consultas por ahora; se reintentará más tarde")
	}
	return nil, fmt.Errorf("GitHub respondió %s", resp.Status)
}

// Download descarga el ejecutable de arch de la versión r en dir y lo
// verifica con checksums.txt (y su firma, si hay clave pública). Devuelve la
// ruta del ejecutable verificado.
func (c *Client) Download(ctx context.Context, r *Release, arch, dir string, progress Progress) (string, error) {
	exe, ok := r.firstAsset(exeCandidates(arch))
	if !ok {
		return "", fmt.Errorf("la versión %s no incluye %s", r.Tag, ExeAssetName(arch))
	}
	name := exe.Name
	sumsAsset, ok := r.firstAsset(checksumCandidates)
	if !ok {
		return "", fmt.Errorf("la versión %s no incluye %s: no se puede verificar", r.Tag, ChecksumsName)
	}
	sums, err := c.fetch(ctx, sumsAsset.URL, maxSmall)
	if err != nil {
		return "", err
	}
	if c.PublicKey != "" {
		sigAsset, ok := r.Asset(SignatureName)
		if !ok {
			return "", fmt.Errorf("la versión %s no está firmada: no se instalará", r.Tag)
		}
		sig, err := c.fetch(ctx, sigAsset.URL, maxSmall)
		if err != nil {
			return "", err
		}
		if err := VerifySignature(sums, sig, c.PublicKey); err != nil {
			return "", err
		}
	}
	want := ParseChecksums(sums)[strings.ToLower(name)]
	if want == "" {
		return "", fmt.Errorf("%s no tiene el hash de %s", ChecksumsName, name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	final := filepath.Join(dir, fmt.Sprintf("appguard-%s-%s.exe", r.Version(), arch))
	if sum, err := fileSHA256(final); err == nil && sum == want {
		return final, nil // ya descargado y verificado
	}
	part := final + ".part"
	defer os.Remove(part)
	if err := c.download(ctx, exe, part, progress); err != nil {
		return "", err
	}
	sum, err := fileSHA256(part)
	if err != nil {
		return "", err
	}
	if sum != want {
		return "", fmt.Errorf("el ejecutable descargado no coincide con su SHA-256 (esperado %s…, obtenido %s…): no se instalará", want[:12], sum[:12])
	}
	if err := checkPE(part); err != nil {
		return "", err
	}
	_ = os.Remove(final)
	if err := os.Rename(part, final); err != nil {
		return "", err
	}
	return final, nil
}

func (c *Client) download(ctx context.Context, a Asset, dst string, progress Progress) error {
	resp, err := c.get(ctx, a.URL, "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub respondió %s al descargar %s", resp.Status, a.Name)
	}
	total := a.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	var done int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > maxExe {
				f.Close()
				return errors.New("el ejecutable es demasiado grande")
			}
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return fmt.Errorf("descarga interrumpida: %w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if a.Size > 0 && done != a.Size {
		return fmt.Errorf("descarga incompleta (%d de %d bytes)", done, a.Size)
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkPE comprueba que es un ejecutable de Windows.
func checkPE(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil || !bytes.Equal(head, []byte("MZ")) {
		return errors.New("el archivo descargado no es un ejecutable de Windows")
	}
	return nil
}

// Cleanup borra descargas antiguas (deja la de keep, si se indica).
func Cleanup(dir, keep string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if keep != "" && strings.EqualFold(p, keep) {
			continue
		}
		if strings.HasSuffix(strings.ToLower(e.Name()), ".exe") || strings.HasSuffix(e.Name(), ".part") {
			_ = os.Remove(p)
		}
	}
}
