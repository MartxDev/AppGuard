//go:build windows

package space

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

// dockerExe busca la orden docker.
func dockerExe() string {
	if p, err := exec.LookPath("docker"); err == nil {
		return p
	}
	for _, pf := range []string{os.Getenv("ProgramFiles"), `C:\Program Files`} {
		p := wpath.Join(pf, `Docker\Docker\resources\bin\docker.exe`)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// docker ejecuta una orden de Docker sin ventana.
func docker(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	exe := dockerExe()
	if exe == "" {
		return "", errors.New("Docker no está instalado")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), errors.New("docker: tiempo de espera agotado")
	}
	if err != nil {
		msg := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("docker %s: %s", args[0], firstLine(msg))
	}
	return string(out), nil
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// dockerState es lo que se sabe de Docker en este disco.
type dockerState struct {
	Disk    string // disco virtual (vhdx)
	Alloc   int64  // lo que ocupa en Windows
	Sparse  bool
	Running bool // el motor responde
	DF      DockerDF
	Detail  DockerDetail
	Active  int // contenedores en marcha
	Warn    string
}

// findDockerDisk busca el disco virtual de Docker Desktop en el disco vol.
func findDockerDisk(env Env, vol Volume) string {
	var bases []string
	if env.LocalAppData != "" {
		bases = append(bases, env.LocalAppData)
	}
	for _, p := range env.Profiles {
		bases = append(bases, wpath.Join(p.Dir, `AppData\Local`))
	}
	for _, b := range bases {
		for _, d := range DockerDisks {
			p := wpath.Join(b, d)
			if !wpath.HasPrefix(p, vol.Root) {
				continue
			}
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && CheckDockerDisk(p, env) == nil {
				return p
			}
		}
	}
	return ""
}

// probeDocker mira el disco de Docker y, si el motor está en marcha, lo que
// ocupa cada cosa. Sin disco en este volumen devuelve nil.
func probeDocker(ctx context.Context, env Env, vol Volume) *dockerState {
	disk := findDockerDisk(env, vol)
	if disk == "" {
		return nil
	}
	st := &dockerState{Disk: disk}
	if fi, err := os.Stat(disk); err == nil {
		st.Alloc = fi.Size()
		attrs, _, _, _ := attrsOf(fi)
		if attrs&windows.FILE_ATTRIBUTE_SPARSE_FILE != 0 {
			st.Sparse = true
			if n, err := compressedSize(disk); err == nil {
				st.Alloc = n
			}
		}
	}
	if dockerExe() == "" {
		st.Warn = "No se encuentra la orden docker: solo se puede compactar su disco."
		return st
	}
	if _, err := docker(ctx, 20*time.Second, "version", "--format", "{{.Server.Version}}"); err != nil {
		st.Warn = "Docker Desktop está cerrado: ábrelo y vuelve a analizar para ver sus imágenes y su caché."
		return st
	}
	out, err := docker(ctx, 2*time.Minute, "system", "df", "--format", "{{json .}}")
	if err == nil {
		st.DF, err = ParseDockerDF(out)
	}
	if err != nil {
		st.Warn = "No se pudo leer lo que ocupa Docker: " + err.Error()
		return st
	}
	if out, err := docker(ctx, 3*time.Minute, "system", "df", "-v", "--format", "{{json .}}"); err == nil {
		st.Detail, _ = ParseDockerDetail(out)
	}
	if out, err := docker(ctx, 20*time.Second, "ps", "-q"); err == nil {
		st.Active = len(strings.Fields(out))
	}
	st.Running = true
	return st
}

// removeDockerImage borra una imagen sin usar por sus etiquetas, solo las
// que siguen apuntando a la misma imagen que en el análisis (si se ha vuelto
// a compilar con esa etiqueta, la nueva no se toca). Sin --force: Docker se
// niega si algún contenedor, aunque esté parado, la usa.
func removeDockerImage(ctx context.Context, arg string) (string, error) {
	id, refs, err := DockerImageArg(arg)
	if err != nil {
		return "", err
	}
	var rm []string
	for _, r := range refs {
		out, err := docker(ctx, time.Minute, "image", "inspect", "--format", "{{.Id}}", "--", r)
		if err == nil && strings.TrimSpace(out) == id {
			rm = append(rm, r)
		}
	}
	if len(refs) == 0 {
		rm = []string{id}
	}
	if len(rm) == 0 {
		return "", skip("la imagen ha cambiado desde el análisis")
	}
	return docker(ctx, 10*time.Minute, append([]string{"image", "rm", "--"}, rm...)...)
}

// dockerSlack es lo que ocupa el sistema de Docker dentro de su disco
// además de imágenes, contenedores, volúmenes y caché (se deja de margen al
// estimar lo que recupera la compactación).
const dockerSlack = 3 << 30

// runDockerCommand ejecuta una de las limpiezas fijas de Docker.
func runDockerCommand(ctx context.Context, op Op) (string, error) {
	var args []string
	switch op.Command {
	case CmdDockerImage:
		return removeDockerImage(ctx, op.Arg)
	case CmdDockerBuildCache:
		args = []string{"builder", "prune", "--all", "--force"}
	case CmdDockerDangling:
		args = []string{"image", "prune", "--force"}
	case CmdDockerContainers:
		args = []string{"container", "prune", "--force"}
	case CmdDockerVolume:
		if !dockerVolumeRe.MatchString(op.Arg) {
			return "", fmt.Errorf("nombre de volumen no válido: %q", op.Arg)
		}
		args = []string{"volume", "rm", "--", op.Arg}
	default:
		return "", fmt.Errorf("orden de Docker desconocida: %q", op.Command)
	}
	return docker(ctx, 30*time.Minute, args...)
}

// dockerProcs son los procesos de Docker Desktop que tienen abierto su disco.
var dockerProcs = []string{"docker desktop.exe", "com.docker.backend.exe", "com.docker.build.exe", "com.docker.dev-envs.exe", "vpnkit.exe"}

func dockerDesktopRunning() bool {
	run := runningProcs()
	for _, p := range dockerProcs {
		if run[p] {
			return true
		}
	}
	return false
}

// stopDockerDesktop cierra Docker Desktop y espera a que suelte su disco.
func stopDockerDesktop(ctx context.Context, disk string, log func(string)) error {
	if dockerDesktopRunning() {
		log("Cerrando Docker Desktop…")
		if _, err := docker(ctx, 2*time.Minute, "desktop", "stop"); err != nil {
			// Versiones anteriores a «docker desktop»: su propia orden.
			cli := wpath.Join(os.Getenv("ProgramFiles"), `Docker\Docker\DockerCli.exe`)
			if _, err2 := os.Stat(cli); err2 == nil {
				_, _ = winutil.Run(2*time.Minute, cli, "-Shutdown")
			}
		}
		deadline := time.Now().Add(2 * time.Minute)
		for dockerDesktopRunning() {
			if time.Now().After(deadline) {
				return errors.New("Docker Desktop no se ha cerrado: ciérralo tú y vuelve a intentarlo")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	// Solo las distribuciones de Docker: el resto de WSL sigue igual.
	wsl := winutil.System32("wsl.exe")
	for _, d := range []string{"docker-desktop", "docker-desktop-data"} {
		_, _ = winutil.Run(time.Minute, wsl, "--terminate", d)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if err := exclusiveCheck(disk); err == nil {
			return nil
		} else if time.Now().After(deadline) {
			return fmt.Errorf("el disco de Docker sigue en uso: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// exclusiveCheck abre el archivo sin compartirlo: falla si alguien lo usa.
func exclusiveCheck(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	return windows.CloseHandle(h)
}

// compactDockerDisk cierra Docker y compacta su disco virtual con diskpart
// (en solo lectura: diskpart no cambia el contenido, solo devuelve a Windows
// el espacio libre de dentro). Devuelve lo que ha bajado el archivo.
func compactDockerDisk(ctx context.Context, disk string, dry bool, log func(string)) (int64, error) {
	if out, err := docker(ctx, 20*time.Second, "ps", "-q"); err == nil && strings.TrimSpace(out) != "" {
		return 0, errors.New("hay contenedores en marcha: páralos antes de compactar")
	}
	fi, err := os.Stat(disk)
	if err != nil {
		return 0, err
	}
	before := fi.Size()
	if dry {
		log(fmt.Sprintf("Se cerraría Docker Desktop y se compactaría %s (%s ahora)", disk, fmtBytes(before)))
		return 0, nil
	}
	if err := stopDockerDesktop(ctx, disk, log); err != nil {
		return 0, err
	}
	log("Compactando el disco de Docker (puede tardar unos minutos)…")
	dir, err := os.MkdirTemp("", "appguard-space-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	script := wpath.Join(dir, "compact.txt")
	body := fmt.Sprintf("select vdisk file=\"%s\"\r\nattach vdisk readonly\r\ncompact vdisk\r\ndetach vdisk\r\n", disk)
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		return 0, err
	}
	diskpart := winutil.System32("diskpart.exe")
	_, runErr := winutil.Run(time.Hour, diskpart, "/s", script)
	// Si algo ha fallado a medias, el disco no puede quedarse conectado.
	detach := wpath.Join(dir, "detach.txt")
	if os.WriteFile(detach, []byte(fmt.Sprintf("select vdisk file=\"%s\"\r\ndetach vdisk noerr\r\n", disk)), 0o600) == nil {
		_, _ = winutil.Run(5*time.Minute, diskpart, "/s", detach)
	}
	fi, err = os.Stat(disk)
	if err != nil {
		return 0, err
	}
	freed := before - fi.Size()
	if freed < 0 {
		freed = 0
	}
	if runErr != nil {
		return freed, fmt.Errorf("diskpart: %v", firstLine(runErr.Error()))
	}
	return freed, nil
}
