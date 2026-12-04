package space

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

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
