package space

import (
	"bufio"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	dockerIDRe  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	dockerRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,511}$`)
)

// DockerImageArg separa el argumento de CmdDockerImage: el ID completo de
// la imagen y sus etiquetas (repo:tag), si tiene. Se borra por etiqueta y
// solo si cada etiqueta sigue apuntando a ese ID.
func DockerImageArg(arg string) (id string, refs []string, err error) {
	f := strings.Fields(arg)
	if len(f) == 0 || len(f) > 33 || !dockerIDRe.MatchString(f[0]) {
		return "", nil, fmt.Errorf("imagen de Docker no válida: %q", arg)
	}
	for _, r := range f[1:] {
		if !dockerRefRe.MatchString(r) || dockerIDRe.MatchString(r) {
			return "", nil, fmt.Errorf("etiqueta de Docker no válida: %q", r)
		}
	}
	return f[0], f[1:], nil
}

// UnusedImage es una imagen sin contenedores (ni siquiera parados) y con
// etiqueta: se puede borrar ella sola.
type UnusedImage struct {
	ID    string
	Refs  []string
	Bytes int64
}

// UnusedImages agrupa por ID las imágenes con etiqueta que no usa ningún
// contenedor (una imagen con varias etiquetas sale una vez).
func UnusedImages(imgs []DockerImage) []UnusedImage {
	var out []UnusedImage
	at := map[string]int{}
	for _, im := range imgs {
		if im.Containers > 0 || im.Dangling() || !dockerIDRe.MatchString(im.ID) {
			continue
		}
		i, ok := at[im.ID]
		if !ok {
			i = len(out)
			at[im.ID] = i
			out = append(out, UnusedImage{ID: im.ID})
		}
		u := &out[i]
		if im.Repository != "<none>" && im.Tag != "<none>" {
			if ref := im.Repository + ":" + im.Tag; dockerRefRe.MatchString(ref) {
				u.Refs = append(u.Refs, ref)
			}
		}
		u.Bytes = max(u.Bytes, im.Unique)
	}
	return out
}

// Arg es el argumento de CmdDockerImage para esta imagen.
func (u UnusedImage) Arg() string { return strings.Join(append([]string{u.ID}, u.Refs...), " ") }

// Name es cómo se enseña.
func (u UnusedImage) Name() string {
	if len(u.Refs) == 0 {
		return "Imagen " + strings.TrimPrefix(u.ID, "sha256:")[:12]
	}
	if len(u.Refs) > 1 {
		return fmt.Sprintf("%s (y %d etiquetas más)", u.Refs[0], len(u.Refs)-1)
	}
	return u.Refs[0]
}

// ParseDockerSize convierte un tamaño de Docker («8.087GB», «498.7MB
// (99%)», «0B») en bytes. Docker usa unidades del SI (1 kB = 1000 B).
func ParseDockerSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("tamaño vacío")
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, fmt.Errorf("tamaño no válido: %q", s)
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, err
	}
	mult := map[string]float64{
		"b": 1, "kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}
	u := strings.ToLower(strings.TrimSpace(s[i:]))
	m, ok := mult[u]
	if !ok {
		return 0, fmt.Errorf("unidad desconocida en %q", s)
	}
	return int64(v * m), nil
}

// DockerDF es el resumen de «docker system df».
type DockerDF struct {
	Images, Containers, Volumes, BuildCache DockerUsage
}

// DockerUsage es una fila del resumen.
type DockerUsage struct {
	Total, Active     int
	Size, Reclaimable int64
}

// ParseDockerDF lee la salida de «docker system df --format '{{json .}}'».
func ParseDockerDF(out string) (DockerDF, error) {
	var df DockerDF
	n := 0
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var row struct {
			Type, TotalCount, Active, Size, Reclaimable string
		}
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		u := DockerUsage{}
		u.Total, _ = strconv.Atoi(row.TotalCount)
		u.Active, _ = strconv.Atoi(row.Active)
		u.Size, _ = ParseDockerSize(row.Size)
		u.Reclaimable, _ = ParseDockerSize(row.Reclaimable)
		switch row.Type {
		case "Images":
			df.Images = u
		case "Containers":
			df.Containers = u
		case "Local Volumes":
			df.Volumes = u
		case "Build Cache":
			df.BuildCache = u
		default:
			continue
		}
		n++
	}
	if n == 0 {
		return df, fmt.Errorf("salida de docker system df sin datos")
	}
	return df, nil
}

// Total es lo que ocupa todo Docker según su resumen.
func (d DockerDF) Total() int64 {
	return d.Images.Size + d.Containers.Size + d.Volumes.Size + d.BuildCache.Size
}

// DockerImage es una imagen del detalle de «docker system df -v».
type DockerImage struct {
	ID, Repository, Tag string
	Containers          int
	Unique              int64 // lo que solo ocupa ella (se libera al borrarla)
	Created             string
}

// Dangling indica una imagen sin etiqueta.
func (i DockerImage) Dangling() bool { return i.Repository == "<none>" && i.Tag == "<none>" }

// DockerVolume es un volumen del detalle.
type DockerVolume struct {
	Name      string
	Links     int // contenedores que lo usan
	Size      int64
	Anonymous bool
}

// DockerDetail es el detalle de «docker system df -v --format '{{json .}}'».
type DockerDetail struct {
	Images  []DockerImage
	Volumes []DockerVolume
}

// ParseDockerDetail lee el detalle.
func ParseDockerDetail(out string) (DockerDetail, error) {
	var raw struct {
		Images []struct {
			ID, Repository, Tag, Containers, UniqueSize, Size, CreatedSince string
		}
		Volumes []struct {
			Name, Links, Size, Labels string
		}
	}
	out = strings.TrimSpace(out)
	if i := strings.IndexByte(out, '{'); i > 0 {
		out = out[i:]
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return DockerDetail{}, fmt.Errorf("detalle de Docker no válido: %w", err)
	}
	var d DockerDetail
	for _, im := range raw.Images {
		x := DockerImage{ID: im.ID, Repository: im.Repository, Tag: im.Tag, Created: im.CreatedSince}
		x.Containers, _ = strconv.Atoi(im.Containers)
		if u, err := ParseDockerSize(im.UniqueSize); err == nil {
			x.Unique = u
		} else if s, err := ParseDockerSize(im.Size); err == nil {
			x.Unique = s
		}
		d.Images = append(d.Images, x)
	}
	for _, v := range raw.Volumes {
		x := DockerVolume{Name: v.Name, Anonymous: strings.Contains(v.Labels, "com.docker.volume.anonymous")}
		x.Links, _ = strconv.Atoi(v.Links)
		x.Size, _ = ParseDockerSize(v.Size)
		d.Volumes = append(d.Volumes, x)
	}
	return d, nil
}
