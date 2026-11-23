// Package uninstall ejecuta los desinstaladores oficiales y la limpieza
// forzada. Este archivo contiene la lógica pura (parseo de UninstallString,
// detección del tipo de instalador y GUID de MSI) y no depende de Windows.
package uninstall

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"appguard/internal/config"
	"appguard/internal/wpath"
)

// InstallerType es la tecnología del desinstalador.
type InstallerType int

const (
	TypeUnknown InstallerType = iota
	TypeMSI
	TypeInno
	TypeNSIS
	TypeInstallShield
	TypeSquirrel
	TypeBurn
	TypeQuiet // QuietUninstallString proporcionado por la app
)

func (t InstallerType) String() string {
	return [...]string{"desconocido", "MSI", "Inno Setup", "NSIS", "InstallShield", "Squirrel", "WiX Burn", "silencioso (QuietUninstallString)"}[t]
}

// SplitCommandLine separa una línea de comandos en ejecutable y argumentos.
// Admite rutas sin comillas con espacios ("C:\Program Files\x\uninst.exe /S").
func SplitCommandLine(s string) (exe, args string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if s[0] == '"' {
		if i := strings.IndexByte(s[1:], '"'); i >= 0 {
			return s[1 : i+1], strings.TrimSpace(s[i+2:])
		}
		return strings.Trim(s, `"`), ""
	}
	low := strings.ToLower(s)
	from := 0
	for {
		i := strings.Index(low[from:], ".exe")
		if i < 0 {
			break
		}
		end := from + i + 4
		if end == len(s) || s[end] == ' ' || s[end] == '\t' {
			return s[:end], strings.TrimSpace(s[end:])
		}
		from = end
	}
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

var guidRe = regexp.MustCompile(`\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}`)

// ExtractProductCode devuelve el primer {GUID} encontrado en s, en mayúsculas.
func ExtractProductCode(s string) string {
	return strings.ToUpper(guidRe.FindString(s))
}

// IsGUID indica si s es exactamente un {GUID}.
func IsGUID(s string) bool {
	m := guidRe.FindString(s)
	return m != "" && len(m) == len(strings.TrimSpace(s))
}

func reverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

// PackGUID convierte un GUID al formato "comprimido" que usa Windows Installer
// en HKCR\Installer\Products y en UserData.
func PackGUID(guid string) (string, error) {
	g := strings.ToUpper(strings.Trim(strings.TrimSpace(guid), "{}"))
	p := strings.Split(g, "-")
	if len(p) != 5 || len(p[0]) != 8 || len(p[1]) != 4 || len(p[2]) != 4 || len(p[3]) != 4 || len(p[4]) != 12 {
		return "", fmt.Errorf("GUID no válido: %q", guid)
	}
	var b strings.Builder
	b.WriteString(reverse(p[0]))
	b.WriteString(reverse(p[1]))
	b.WriteString(reverse(p[2]))
	tail := p[3] + p[4]
	for i := 0; i+1 < len(tail); i += 2 {
		b.WriteByte(tail[i+1])
		b.WriteByte(tail[i])
	}
	return b.String(), nil
}

var innoRe = regexp.MustCompile(`(?i)^unins\d{3}\.exe$`)

// DetectType deduce la tecnología del desinstalador. fileHint puede contener
// bytes/cadenas del propio ejecutable (p.ej. "Nullsoft") si se conocen.
func DetectType(e config.UninstallEntry, fileHint string) InstallerType {
	exe, args := SplitCommandLine(e.UninstallString)
	base := strings.ToLower(wpath.Base(exe))
	largs := strings.ToLower(args)
	switch {
	case base == "msiexec.exe" || base == "msiexec":
		return TypeMSI
	case e.WindowsInstaller && (e.ProductCode != "" || ExtractProductCode(e.UninstallString) != "" || IsGUID(wpath.Base(e.Key))):
		return TypeMSI
	case innoRe.MatchString(base):
		return TypeInno
	case base == "update.exe" && strings.Contains(largs, "--uninstall"):
		return TypeSquirrel
	case strings.Contains(strings.ToLower(exe), `\package cache\`) && strings.Contains(largs, "/uninstall"):
		return TypeBurn
	case strings.Contains(fileHint, "Nullsoft") || strings.Contains(fileHint, "NSIS"):
		return TypeNSIS
	case strings.Contains(fileHint, "Inno Setup"):
		return TypeInno
	case strings.Contains(largs, "-runfromtemp") || strings.Contains(strings.ToLower(exe), "installshield installation information"):
		return TypeInstallShield
	case base == "uninst.exe" || base == "uninstall.exe" || base == "uninstaller.exe" || strings.HasPrefix(base, "uninst"):
		return TypeNSIS // la mayoría de "uninst*.exe" sin pistas son NSIS
	}
	return TypeUnknown
}

func appendArgs(args string, extra ...string) string {
	la := strings.ToLower(args)
	out := args
	for _, x := range extra {
		if !strings.Contains(la, strings.ToLower(x)) {
			out = strings.TrimSpace(out + " " + x)
		}
	}
	return out
}

func quote(exe string) string {
	exe = strings.Trim(exe, `"`)
	if strings.ContainsAny(exe, " \t\\") {
		return `"` + exe + `"`
	}
	return exe
}

// SilentCommand construye la línea de comandos silenciosa para desinstalar.
func SilentCommand(e config.UninstallEntry, fileHint string) (string, InstallerType, error) {
	if q := strings.TrimSpace(e.QuietUninstallString); q != "" {
		exe, args := SplitCommandLine(q)
		if strings.EqualFold(wpath.Base(exe), "msiexec.exe") {
			args = strings.Replace(args, "/I{", "/X{", 1)
			args = strings.Replace(args, "/i{", "/x{", 1)
		}
		return strings.TrimSpace(quote(exe) + " " + args), TypeQuiet, nil
	}
	t := DetectType(e, fileHint)
	exe, args := SplitCommandLine(e.UninstallString)
	switch t {
	case TypeMSI:
		code := strings.ToUpper(strings.TrimSpace(e.ProductCode))
		if code == "" {
			code = ExtractProductCode(e.UninstallString)
		}
		if code == "" && IsGUID(wpath.Base(e.Key)) {
			code = strings.ToUpper(wpath.Base(e.Key))
		}
		if code == "" {
			return "", t, fmt.Errorf("no se encontró el código de producto MSI")
		}
		return "msiexec.exe /x " + code + " /qn /norestart REBOOT=ReallySuppress", t, nil
	case TypeInno:
		return quote(exe) + " " + appendArgs(args, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-"), t, nil
	case TypeNSIS:
		return strings.TrimSpace(quote(exe) + " " + appendArgs(args, "/S")), t, nil
	case TypeSquirrel:
		return quote(exe) + " --uninstall -s", t, nil
	case TypeBurn:
		return quote(exe) + " " + appendArgs(args, "/quiet", "/norestart"), t, nil
	case TypeInstallShield:
		return strings.TrimSpace(quote(exe) + " " + appendArgs(args, "-s")), t, nil
	}
	if exe == "" {
		return "", t, fmt.Errorf("la entrada no tiene UninstallString")
	}
	return strings.TrimSpace(quote(exe) + " " + appendArgs(args, "/S")), t, nil
}

// ---------------------------------------------------------------------------
// Accesos directos

func asciiLower(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

// ShortcutReferences indica si el contenido de un .lnk/.url contiene alguna
// de las rutas indicadas (en ANSI o UTF-16LE, sin distinguir mayúsculas).
func ShortcutReferences(data []byte, paths []string) bool {
	low := asciiLower(data)
	for _, p := range paths {
		p = strings.ToLower(wpath.Norm(p))
		if len(p) < 6 {
			continue
		}
		if bytes.Contains(low, []byte(p)) || bytes.Contains(low, utf16le(p)) {
			return true
		}
	}
	return false
}
