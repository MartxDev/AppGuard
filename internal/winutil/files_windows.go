//go:build windows

package winutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/sys/windows"
)

var fileFullSD = mustSD("D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)")

// isReparse indica si la ruta es un enlace simbólico o una unión (junction).
// Nunca se cambian permisos ni se recorre a través de ellas.
func isReparse(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func clearAttrs(path string) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return
	}
	mask := uint32(windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_HIDDEN)
	if a&mask != 0 {
		na := a &^ mask
		if na == 0 {
			na = windows.FILE_ATTRIBUTE_NORMAL
		}
		_ = windows.SetFileAttributes(p, na)
	}
}

func takeOwner(path string) {
	_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, adminsSID(), nil, nil, nil)
}

func grantFull(path string) {
	if dacl, _, err := fileFullSD.DACL(); err == nil {
		_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
}

// walkNoReparse recorre el árbol sin entrar en enlaces/uniones.
func walkNoReparse(root string, fn func(path string, isDir bool)) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			fn(p, d != nil && d.IsDir())
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p != root && isReparse(p) {
			fn(p, false)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fn(p, d.IsDir())
		return nil
	})
}

// ForceRemoveAll borra un archivo o carpeta aunque esté protegido:
//  1. intento normal;
//  2. quita atributos de solo lectura/sistema, toma la propiedad y da control
//     total a Administradores (sin atravesar enlaces);
//  3. lo que siga bloqueado (en uso) se programa para borrarse al reiniciar.
//
// Devuelve las rutas que quedan pendientes de reinicio.
func ForceRemoveAll(path string) (pending []string, err error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if os.RemoveAll(path) == nil {
		return nil, nil
	}
	EnableAdminPrivileges()
	if isReparse(path) {
		_ = os.Remove(path)
	} else {
		walkNoReparse(path, func(p string, _ bool) {
			if !isReparse(p) {
				takeOwner(p)
			}
			clearAttrs(p)
		})
		grantFull(path)
	}
	if os.RemoveAll(path) == nil {
		return nil, nil
	}
	// Segundo intento entrada a entrada, del más profundo al menos profundo.
	var entries []string
	walkNoReparse(path, func(p string, _ bool) { entries = append(entries, p) })
	sort.Slice(entries, func(i, j int) bool { return len(entries[i]) > len(entries[j]) })
	for _, p := range entries {
		if !isReparse(p) {
			grantFull(p)
		}
		clearAttrs(p)
		if os.Remove(p) == nil {
			continue
		}
		// En uso (o carpeta con contenido pendiente): se programa para el
		// reinicio; el orden (más profundo primero) se respeta al arrancar.
		if DeleteOnReboot(p) == nil {
			pending = append(pending, p)
		}
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if len(pending) > 0 {
		return pending, nil
	}
	return nil, errors.New("no se pudo borrar ni programar para el reinicio")
}

// DeleteOnReboot programa el borrado de un archivo o carpeta vacía al reiniciar.
func DeleteOnReboot(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}

// PathExists indica si existe un archivo o carpeta.
func PathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// SetFileSecurity aplica un descriptor SDDL (propietario y DACL) a una ruta.
func SetFileSecurity(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	info := windows.SECURITY_INFORMATION(0)
	owner, _, _ := sd.Owner()
	dacl, _, _ := sd.DACL()
	if owner != nil {
		info |= windows.OWNER_SECURITY_INFORMATION
	}
	if dacl != nil {
		info |= windows.DACL_SECURITY_INFORMATION
		ctl, _, _ := sd.Control()
		if ctl&windows.SE_DACL_PROTECTED != 0 {
			info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
		} else {
			info |= windows.UNPROTECTED_DACL_SECURITY_INFORMATION
		}
	}
	EnableAdminPrivileges()
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, owner, nil, dacl, nil)
}
