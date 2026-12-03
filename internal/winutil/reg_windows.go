//go:build windows

package winutil

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"appguard/internal/wpath"
)

// Profile es un perfil de usuario local.
type Profile struct {
	SID    string
	Dir    string
	Loaded bool // su hive está cargado en HKU (sesión iniciada)
}

const profileListKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

// UsersDir devuelve la carpeta de perfiles (normalmente C:\Users).
func UsersDir() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("ProfilesDirectory"); err == nil && v != "" {
			return ExpandEnv(v)
		}
	}
	return envOr("SystemDrive", "C:") + `\Users`
}

// Profiles lista los perfiles de usuarios reales (no cuentas de servicio).
func Profiles() []Profile {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	sids, _ := k.ReadSubKeyNames(-1)
	var out []Profile
	for _, sid := range sids {
		if !strings.HasPrefix(sid, "S-1-5-21-") && !strings.HasPrefix(sid, "S-1-12-1-") {
			continue
		}
		if strings.HasSuffix(strings.ToLower(sid), ".bak") {
			continue
		}
		sk, err := registry.OpenKey(k, sid, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		dir, _, err := sk.GetStringValue("ProfileImagePath")
		sk.Close()
		if err != nil || dir == "" {
			continue
		}
		dir = wpath.Norm(ExpandEnv(dir))
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		p := Profile{SID: sid, Dir: dir}
		if hk, err := registry.OpenKey(registry.USERS, sid, registry.QUERY_VALUE); err == nil {
			hk.Close()
			p.Loaded = true
		}
		out = append(out, p)
	}
	return out
}

// ProfileDirs devuelve solo las carpetas de los perfiles.
func ProfileDirs() []string {
	var out []string
	for _, p := range Profiles() {
		out = append(out, p.Dir)
	}
	return out
}

// LoadedUserSIDs devuelve los SID con hive cargado en HKU.
func LoadedUserSIDs() []string {
	k, err := registry.OpenKey(registry.USERS, "", registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	var out []string
	for _, n := range names {
		if (strings.HasPrefix(n, "S-1-5-21-") || strings.HasPrefix(n, "S-1-12-1-")) && !strings.HasSuffix(strings.ToUpper(n), "_CLASSES") {
			out = append(out, n)
		}
	}
	return out
}

// UserName traduce un SID a DOMINIO\usuario (o devuelve el SID).
func UserName(sid string) string {
	s, err := windows.StringToSid(sid)
	if err != nil {
		return sid
	}
	acc, dom, _, err := s.LookupAccount("")
	if err != nil {
		return sid
	}
	if dom != "" {
		return dom + `\` + acc
	}
	return acc
}

// ---------------------------------------------------------------------------
// Registro

// Key es una clave de registro ya separada en raíz + ruta.
type Key struct {
	Root     registry.Key
	RootName string // HKLM o HKU
	Path     string
}

// String devuelve la ruta completa (HKLM\...).
func (k Key) String() string {
	if k.Path == "" {
		return k.RootName
	}
	return k.RootName + `\` + k.Path
}

// ParseKey separa "HKLM\SOFTWARE\..." en raíz y ruta. HKCU no se admite
// directamente: usa ExpandUserKey antes.
func ParseKey(full string) (Key, error) {
	full = strings.Trim(strings.ReplaceAll(full, "/", `\`), `\ `)
	i := strings.IndexByte(full, '\\')
	root, rest := full, ""
	if i >= 0 {
		root, rest = full[:i], full[i+1:]
	}
	switch strings.ToUpper(root) {
	case "HKLM", "HKEY_LOCAL_MACHINE":
		return Key{registry.LOCAL_MACHINE, "HKLM", rest}, nil
	case "HKU", "HKEY_USERS":
		return Key{registry.USERS, "HKU", rest}, nil
	case "HKCR", "HKEY_CLASSES_ROOT":
		p := `SOFTWARE\Classes`
		if rest != "" {
			p += `\` + rest
		}
		return Key{registry.LOCAL_MACHINE, "HKLM", p}, nil
	}
	return Key{}, fmt.Errorf("raíz de registro no admitida: %q", full)
}

// ExpandUserKey convierte HKCU\... y HKU\*\... en una clave por cada
// usuario con sesión cargada. Las demás claves se devuelven tal cual.
func ExpandUserKey(full string) []string {
	f := strings.Trim(full, `\ `)
	up := strings.ToUpper(f)
	var rest string
	switch {
	case strings.HasPrefix(up, `HKCU\`):
		rest = f[5:]
	case strings.HasPrefix(up, `HKEY_CURRENT_USER\`):
		rest = f[len(`HKEY_CURRENT_USER\`):]
	case strings.HasPrefix(up, `HKU\*\`):
		rest = f[6:]
	default:
		return []string{f}
	}
	var out []string
	for _, sid := range LoadedUserSIDs() {
		out = append(out, `HKU\`+sid+`\`+rest)
	}
	return out
}

// KeyExists indica si la clave existe.
func KeyExists(full string) bool {
	k, err := ParseKey(full)
	if err != nil {
		return false
	}
	h, err := registry.OpenKey(k.Root, k.Path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	h.Close()
	return true
}

// OpenRead abre una clave para lectura (vista de 64 bits).
func OpenRead(full string) (registry.Key, error) {
	k, err := ParseKey(full)
	if err != nil {
		return 0, err
	}
	return registry.OpenKey(k.Root, k.Path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
}

// ReadString lee un valor de texto ("" si no existe).
func ReadString(k registry.Key, name string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// ReadDWORD lee un DWORD (0 si no existe).
func ReadDWORD(k registry.Key, name string) uint64 {
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return 0
	}
	return v
}

var (
	advapi32           = windows.NewLazySystemDLL("advapi32.dll")
	procRegDeleteTreeW = advapi32.NewProc("RegDeleteTreeW")
)

func regDeleteTree(root registry.Key, path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procRegDeleteTreeW.Call(uintptr(root), uintptr(unsafe.Pointer(p)))
	if r != 0 {
		return windows.Errno(r)
	}
	return nil
}

// DeleteKeyTree borra una clave y todas sus subclaves. Si falla por permisos
// (claves protegidas con ACL de denegación), toma la propiedad y reintenta.
func DeleteKeyTree(full string) error {
	k, err := ParseKey(full)
	if err != nil {
		return err
	}
	if k.Path == "" {
		return errors.New("no se puede borrar una raíz")
	}
	err = regDeleteTree(k.Root, k.Path)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		EnableAdminPrivileges()
		takeKeyTree(k, 0)
		err = regDeleteTree(k.Root, k.Path)
	}
	if err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return err
	}
	// RegDeleteTree puede dejar la clave vacía en algunas versiones.
	parent, name := splitLast(k.Path)
	if ph, err2 := registry.OpenKey(k.Root, parent, registry.WRITE|registry.WOW64_64KEY); err2 == nil {
		_ = registry.DeleteKey(ph, name)
		ph.Close()
	}
	return nil
}

func splitLast(p string) (string, string) {
	i := strings.LastIndexByte(p, '\\')
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// objectName convierte la clave al formato de SetNamedSecurityInfo.
func objectName(k Key) string {
	root := "MACHINE"
	if k.RootName == "HKU" {
		root = "USERS"
	}
	return root + `\` + k.Path
}

var regFullSD = mustSD("D:P(A;OICI;KA;;;BA)(A;OICI;KA;;;SY)")

func mustSD(s string) *windows.SECURITY_DESCRIPTOR {
	sd, err := windows.SecurityDescriptorFromString(s)
	if err != nil {
		panic(err)
	}
	return sd
}

func adminsSID() *windows.SID {
	sid, _ := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	return sid
}

// takeKeyTree toma la propiedad y da control total a Administradores y
// SYSTEM sobre la clave y sus subclaves (máx. 32 niveles).
func takeKeyTree(k Key, depth int) {
	if depth > 32 {
		return
	}
	name := objectName(k)
	_ = windows.SetNamedSecurityInfo(name, windows.SE_REGISTRY_KEY, windows.OWNER_SECURITY_INFORMATION, adminsSID(), nil, nil, nil)
	if dacl, _, err := regFullSD.DACL(); err == nil {
		_ = windows.SetNamedSecurityInfo(name, windows.SE_REGISTRY_KEY,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
	h, err := registry.OpenKey(k.Root, k.Path, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	subs, _ := h.ReadSubKeyNames(-1)
	h.Close()
	for _, s := range subs {
		takeKeyTree(Key{k.Root, k.RootName, k.Path + `\` + s}, depth+1)
	}
}

// ExportKey guarda una copia .reg de la clave con reg.exe.
func ExportKey(full, file string) error {
	if !KeyExists(full) {
		return nil
	}
	_, err := Run(60*time.Second, System32("reg.exe"), "export", full, file, "/y", "/reg:64")
	return err
}

// DeleteValue borra un valor de una clave.
func DeleteValue(full, name string) error {
	k, err := ParseKey(full)
	if err != nil {
		return err
	}
	h, err := registry.OpenKey(k.Root, k.Path, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return err
	}
	defer h.Close()
	err = h.DeleteValue(name)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	return err
}

// SetString crea la clave si hace falta y escribe un valor REG_SZ.
func SetString(full, name, value string) error {
	k, err := ParseKey(full)
	if err != nil {
		return err
	}
	h, _, err := registry.CreateKey(k.Root, k.Path, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer h.Close()
	return h.SetStringValue(name, value)
}

// CreateKey crea una clave vacía (sin valores).
func CreateKey(full string) error {
	k, err := ParseKey(full)
	if err != nil {
		return err
	}
	h, _, err := registry.CreateKey(k.Root, k.Path, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	return h.Close()
}

// SubKeys lista las subclaves.
func SubKeys(full string) []string {
	h, err := OpenRead(full)
	if err != nil {
		return nil
	}
	defer h.Close()
	n, _ := h.ReadSubKeyNames(-1)
	return n
}

// Values lista los nombres de valores y su contenido como texto.
func Values(full string) map[string]string {
	h, err := OpenRead(full)
	if err != nil {
		return nil
	}
	defer h.Close()
	names, _ := h.ReadValueNames(-1)
	out := map[string]string{}
	for _, n := range names {
		if v, _, err := h.GetStringValue(n); err == nil {
			out[n] = v
		}
	}
	return out
}

// ImportReg restaura un archivo .reg (por ejemplo, una copia de seguridad
// hecha con ExportKey).
func ImportReg(file string) error {
	_, err := Run(60*time.Second, System32("reg.exe"), "import", file, "/reg:64")
	return err
}
