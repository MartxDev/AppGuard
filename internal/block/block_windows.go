//go:build windows

// Package block impide que una app vuelva a ejecutarse o instalarse:
//   - IFEO (Image File Execution Options): Windows lanza AppGuard en lugar del exe.
//   - Tombstone: carpeta vacía con una ACL que deniega crear archivos dentro.
//   - Appx: marca de "desaprovisionado" para que la Store no lo reinstale.
package block

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"appguard/internal/config"
	"appguard/internal/safety"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

const (
	ifeo64 = `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options`
	ifeo32 = `HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows NT\CurrentVersion\Image File Execution Options`
	// DeprovisionedKey es donde Windows guarda los paquetes Appx que no debe
	// volver a aprovisionar.
	DeprovisionedKey = `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Appx\AppxAllUserStore\Deprovisioned`
)

// IFEOKeys devuelve las dos claves IFEO (64 y 32 bits).
func IFEOKeys() []string { return []string{ifeo64, ifeo32} }

// DebuggerValue es el valor que se escribe en IFEO\<exe>\Debugger.
func DebuggerValue() string { return `"` + config.InstalledExe() + `" blocked` }

func isOurs(v string) bool {
	return strings.Contains(strings.ToLower(v), strings.ToLower(config.ExeName)) &&
		strings.Contains(strings.ToLower(v), "blocked")
}

// SetIFEO bloquea la ejecución de un exe por nombre.
func SetIFEO(name string) error {
	if err := safety.CanBlockExe(name); err != nil {
		return err
	}
	var errs []string
	for _, k := range IFEOKeys() {
		if err := winutil.SetString(k+`\`+name, "Debugger", DebuggerValue()); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) == 2 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// IFEOIntact indica si el bloqueo de ese exe sigue en su sitio.
func IFEOIntact(name string) bool {
	h, err := winutil.OpenRead(ifeo64 + `\` + name)
	if err != nil {
		return false
	}
	defer h.Close()
	return isOurs(winutil.ReadString(h, "Debugger"))
}

// RemoveIFEO quita el bloqueo (solo si lo puso AppGuard).
func RemoveIFEO(name string) error {
	for _, k := range IFEOKeys() {
		key := k + `\` + name
		vals := winutil.Values(key)
		if vals == nil || !isOurs(vals["Debugger"]) {
			continue
		}
		if err := winutil.DeleteValue(key, "Debugger"); err != nil {
			return err
		}
		if len(vals) == 1 && len(winutil.SubKeys(key)) == 0 {
			_ = winutil.DeleteKeyTree(key)
		}
	}
	return nil
}

// ListOurIFEO devuelve los exe bloqueados actualmente por AppGuard.
func ListOurIFEO() []string {
	var out []string
	for _, n := range winutil.SubKeys(ifeo64) {
		if IFEOIntact(n) {
			out = append(out, n)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Tombstone

// Deniega a Everyone (SYSTEM incluido) crear archivos/carpetas, escribir
// atributos y borrar; permite leer y listar. Propietario: Administradores.
const tombstoneSDDL = "O:BAD:P(D;OICI;0x10156;;;WD)(A;OICI;0x1200a9;;;WD)"

type marker struct {
	TargetID string    `json:"targetId"`
	Created  time.Time `json:"created"`
	Note     string    `json:"note"`
}

// IsTombstone indica si la carpeta es un tombstone de AppGuard intacto (solo
// contiene el marcador).
func IsTombstone(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 {
		return false
	}
	return strings.EqualFold(ents[0].Name(), config.TombstoneMarker)
}

// HasMarker indica si la carpeta tiene el marcador (aunque esté comprometida).
func HasMarker(dir string) bool {
	return winutil.PathExists(wpath.Join(dir, config.TombstoneMarker))
}

// CreateTombstone crea la carpeta bloqueada. La carpeta no debe existir o
// debe estar vacía.
func CreateTombstone(dir, targetID string, roots safety.Roots) error {
	if err := safety.CheckDeletePath(dir, roots); err != nil {
		return err
	}
	if IsTombstone(dir) {
		return nil
	}
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return fmt.Errorf("la carpeta %q no está vacía (¿pendiente de reinicio?)", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(marker{TargetID: targetID, Created: time.Now(),
		Note: "Carpeta bloqueada por AppGuard para impedir la reinstalación."}, "", "  ")
	if err := os.WriteFile(wpath.Join(dir, config.TombstoneMarker), b, 0o444); err != nil {
		return err
	}
	return winutil.SetFileSecurity(dir, tombstoneSDDL)
}

// RemoveTombstone restablece los permisos y borra la carpeta tombstone.
func RemoveTombstone(dir string) error {
	if !winutil.PathExists(dir) {
		return nil
	}
	if !HasMarker(dir) {
		return fmt.Errorf("%q no es un tombstone de AppGuard", dir)
	}
	_ = winutil.SetFileSecurity(dir, "O:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)")
	_, err := winutil.ForceRemoveAll(dir)
	return err
}

// ---------------------------------------------------------------------------
// Appx

// Deprovision marca el paquete para que Windows no lo reaprovisione.
func Deprovision(packageFamilyName string) error {
	if packageFamilyName == "" {
		return nil
	}
	return winutil.CreateKey(DeprovisionedKey + `\` + packageFamilyName)
}

// Reprovision quita la marca.
func Reprovision(packageFamilyName string) error {
	if packageFamilyName == "" {
		return nil
	}
	return winutil.DeleteKeyTree(DeprovisionedKey + `\` + packageFamilyName)
}
