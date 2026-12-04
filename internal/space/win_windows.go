//go:build windows

package space

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"appguard/internal/proc"
	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetCompressedFileSizeW  = kernel32.NewProc("GetCompressedFileSizeW")
	procGetDiskFreeSpaceW       = kernel32.NewProc("GetDiskFreeSpaceW")
	shell32                     = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperationW        = shell32.NewProc("SHFileOperationW")
	procSHUpdateRecycleBinIcon  = shell32.NewProc("SHUpdateRecycleBinIcon")
	srclient                    = windows.NewLazySystemDLL("srclient.dll")
	procSRRemoveRestorePoint    = srclient.NewProc("SRRemoveRestorePoint")
	errChanged                  = errors.New("ha cambiado desde el análisis")
	errInUse                    = errors.New("está en uso")
	fileAttributeRecallOnOpen   = uint32(0x40000)
	fileAttributeRecallOnAccess = uint32(0x400000)
)

// NewEnv lee las rutas del sistema y los perfiles de usuario.
func NewEnv() Env {
	env := Env{Roots: winutil.Roots(), LocalAppData: os.Getenv("LOCALAPPDATA")}
	for _, p := range winutil.Profiles() {
		env.Profiles = append(env.Profiles, Profile{Dir: p.Dir, SID: p.SID, Name: wpath.Base(p.Dir)})
	}
	return env
}

// Volumes lista los discos fijos y extraíbles con letra.
func Volumes() ([]Volume, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	sys := wpath.Norm(winutil.Roots().SystemDrive)
	var out []Volume
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		t := windows.GetDriveType(p)
		if t != windows.DRIVE_FIXED && t != windows.DRIVE_REMOVABLE {
			continue
		}
		v, err := VolumeInfo(root)
		if err != nil || v.Total == 0 {
			continue // sin medio (lector de tarjetas vacío…)
		}
		v.Removable = t == windows.DRIVE_REMOVABLE
		v.System = wpath.Equal(root, sys)
		out = append(out, v)
	}
	return out, nil
}

// VolumeInfo lee capacidad, espacio libre, etiqueta y tipo de un disco.
func VolumeInfo(root string) (Volume, error) {
	root = wpath.Norm(root)
	if len(root) == 2 {
		root += `\`
	}
	v := Volume{Root: root}
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return v, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return v, err
	}
	v.Total, v.Free = int64(total), int64(free)
	var label, fsName [261]uint16
	var serial, maxLen, flags uint32
	if windows.GetVolumeInformation(p, &label[0], uint32(len(label)), &serial, &maxLen, &flags, &fsName[0], uint32(len(fsName))) == nil {
		v.Label = windows.UTF16ToString(label[:])
		v.FS = windows.UTF16ToString(fsName[:])
	}
	var spc, bps, nfree, ntotal uint32
	if r, _, _ := procGetDiskFreeSpaceW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&spc)), uintptr(unsafe.Pointer(&bps)),
		uintptr(unsafe.Pointer(&nfree)), uintptr(unsafe.Pointer(&ntotal))); r != 0 {
		v.Cluster = int64(spc) * int64(bps)
	}
	if v.Cluster <= 0 {
		v.Cluster = 4096
	}
	v.Media = mediaType(root)
	return v, nil
}

// FreeSpace devuelve el espacio libre de un disco.
func FreeSpace(root string) (int64, error) {
	p, err := windows.UTF16PtrFromString(wpath.Norm(root))
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return int64(free), nil
}

const ioctlStorageQueryProperty = 0x2D1400

// mediaType dice si el disco es SSD, HDD o USB (o "" si no se sabe).
func mediaType(root string) string {
	dev := `\\.\` + strings.TrimSuffix(wpath.Norm(root), `\`)
	p, err := windows.UTF16PtrFromString(dev)
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	query := func(id uint32, out []byte) bool {
		var in [12]byte
		*(*uint32)(unsafe.Pointer(&in[0])) = id // PropertyId; QueryType = 0 (estándar)
		var n uint32
		return windows.DeviceIoControl(h, ioctlStorageQueryProperty, &in[0], uint32(len(in)), &out[0], uint32(len(out)), &n, nil) == nil && n >= 8
	}
	desc := make([]byte, 1024)
	if query(0, desc) { // StorageDeviceProperty: BusType en el desplazamiento 28
		if bus := *(*uint32)(unsafe.Pointer(&desc[28])); bus == 7 { // BusTypeUsb
			return "USB"
		}
	}
	seek := make([]byte, 12)
	if query(7, seek) { // StorageDeviceSeekPenaltyProperty
		if seek[8] != 0 {
			return "HDD"
		}
		return "SSD"
	}
	return ""
}

// attrsOf devuelve los atributos de un fs.FileInfo leído de un directorio.
func attrsOf(fi fs.FileInfo) (attrs uint32, ctime, atime, mtime time.Time) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes, time.Unix(0, d.CreationTime.Nanoseconds()),
			time.Unix(0, d.LastAccessTime.Nanoseconds()), time.Unix(0, d.LastWriteTime.Nanoseconds())
	}
	return 0, time.Time{}, time.Time{}, fi.ModTime()
}

// cloudOnly indica un archivo de OneDrive (u otro proveedor) que no está en
// el disco: no ocupa espacio local.
func cloudOnly(attrs uint32) bool {
	return attrs&(fileAttributeRecallOnAccess|fileAttributeRecallOnOpen|windows.FILE_ATTRIBUTE_OFFLINE) != 0
}

// lastUse es la fecha más reciente de un archivo: creación (copiado),
// modificación o último acceso (si Windows lo registra). Se usa la más
// reciente para no dar por abandonado algo que sí se usa.
func lastUse(ctime, atime, mtime time.Time) time.Time {
	t := mtime
	if ctime.After(t) {
		t = ctime
	}
	if atime.After(t) && !atime.After(time.Now().Add(time.Hour)) {
		t = atime
	}
	return t
}

// allocated estima lo que ocupa de verdad un archivo en el disco: redondeado
// al clúster, 0 si cabe en la MFT o está solo en la nube, y lo real si está
// comprimido o es disperso.
func allocated(path string, size int64, attrs uint32, cluster int64) int64 {
	if cloudOnly(attrs) {
		return 0
	}
	if attrs&(windows.FILE_ATTRIBUTE_COMPRESSED|windows.FILE_ATTRIBUTE_SPARSE_FILE) != 0 && path != "" {
		if n, err := compressedSize(path); err == nil {
			return roundCluster(n, cluster)
		}
	}
	if size < 600 { // los archivos muy pequeños viven dentro de la MFT
		return 0
	}
	return roundCluster(size, cluster)
}

func roundCluster(n, cluster int64) int64 {
	if cluster <= 0 {
		cluster = 4096
	}
	return (n + cluster - 1) / cluster * cluster
}

// compressedSize es el espacio real que ocupa (comprimido o disperso).
func compressedSize(path string) (int64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var high uint32
	low, _, e := procGetCompressedFileSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && e != nil && e != windows.ERROR_SUCCESS {
		return 0, e
	}
	return int64(high)<<32 | int64(uint32(low)), nil
}

// fileIdentity devuelve el número de enlaces y un identificador único del
// archivo (para no contar dos veces los enlaces duros).
func fileIdentity(path string) (links uint32, id string, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, "", err
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, "", err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return 0, "", err
	}
	return info.NumberOfLinks, fmt.Sprintf("%x-%x-%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

// isReparse indica un enlace, unión o punto de montaje (no se atraviesa).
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

// clearReadOnly quita el atributo de solo lectura (las cachés de Go lo
// ponen) para poder borrar.
func clearReadOnly(path string) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	a, err := windows.GetFileAttributes(p)
	if err == nil && a&windows.FILE_ATTRIBUTE_READONLY != 0 {
		_ = windows.SetFileAttributes(p, a&^windows.FILE_ATTRIBUTE_READONLY)
	}
}

// removeFile borra un archivo (sin pasar por la Papelera).
func removeFile(path string) error {
	err := os.Remove(path)
	if err != nil && errors.Is(err, fs.ErrPermission) {
		clearReadOnly(path)
		err = os.Remove(path)
	}
	if err != nil && (errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, fs.ErrPermission)) {
		return fmt.Errorf("%w: %v", errInUse, err)
	}
	return err
}

// removeLink quita un enlace simbólico o una unión sin tocar su destino
// (DeleteFile y RemoveDirectory actúan sobre el enlace, no sobre lo que
// apunta). Solo actúa si de verdad es un punto de reanálisis.
func removeLink(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if a&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return errors.New("no es un enlace")
	}
	if a&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return windows.RemoveDirectory(p)
	}
	return windows.DeleteFile(p)
}

// ---------------------------------------------------------------------------
// Papelera

// BinCapacity es lo que cabe en la Papelera de un disco (0 si está
// desactivada). Si Windows no tiene un valor guardado, se supone el 5 % del
// disco, el más prudente de sus valores por defecto: lo que no quepa se
// avisa como borrado definitivo.
func BinCapacity(v Volume) int64 {
	p, err := windows.UTF16PtrFromString(v.Root)
	if err != nil {
		return 0
	}
	var buf [64]uint16
	if windows.GetVolumeNameForVolumeMountPoint(p, &buf[0], uint32(len(buf))) == nil {
		name := windows.UTF16ToString(buf[:]) // \\?\Volume{GUID}\
		if i, j := strings.IndexByte(name, '{'), strings.IndexByte(name, '}'); i >= 0 && j > i {
			key := `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket\Volume\` + name[i:j+1]
			if k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE); err == nil {
				defer k.Close()
				if nuke, _, err := k.GetIntegerValue("NukeOnDelete"); err == nil && nuke != 0 {
					return 0
				}
				if mb, _, err := k.GetIntegerValue("MaxCapacity"); err == nil && mb > 0 {
					return int64(mb) << 20
				}
			}
		}
	}
	return v.Total / 20
}

type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete           = 3
	fofSilent          = 0x0004
	fofNoConfirmation  = 0x0010
	fofAllowUndo       = 0x0040
	fofNoConfirmMkdir  = 0x0200
	fofNoErrorUI       = 0x0400
	fofWantNukeWarning = 0x4000
)

// recycle envía un archivo o carpeta a la Papelera. Quien llama comprueba
// antes que cabe (si no, Windows lo borraría definitivamente).
func recycle(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil {
		defer windows.CoUninitialize()
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // doble terminador
	op := shFileOpStruct{wFunc: foDelete, pFrom: &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofNoConfirmMkdir | fofWantNukeWarning}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return fmt.Errorf("Windows no pudo enviarlo a la Papelera (código %#x)", r)
	}
	if op.fAnyOperationsAborted != 0 {
		return errors.New("se canceló el envío a la Papelera")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("sigue en su sitio después de enviarlo a la Papelera")
	}
	return nil
}

// updateBinIcon avisa al Explorador de que la Papelera ha cambiado.
func updateBinIcon() { procSHUpdateRecycleBinIcon.Call() }

// ---------------------------------------------------------------------------
// Procesos

// runningProcs devuelve los nombres (en minúsculas) de los procesos abiertos.
func runningProcs() map[string]bool {
	out := map[string]bool{}
	ps, err := proc.Snapshot()
	if err != nil {
		return out
	}
	for _, p := range ps {
		out[strings.ToLower(p.Name)] = true
	}
	return out
}

// ---------------------------------------------------------------------------
// Puntos de restauración

// removeRestorePoint borra un punto de restauración (y su instantánea) con
// la API oficial de Restaurar sistema.
func removeRestorePoint(seq uint32) error {
	if err := procSRRemoveRestorePoint.Find(); err != nil {
		return err
	}
	r, _, _ := procSRRemoveRestorePoint.Call(uintptr(seq))
	if r != 0 {
		return fmt.Errorf("SRRemoveRestorePoint(%d): código %d", seq, r)
	}
	return nil
}
