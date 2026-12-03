//go:build windows

// Package winutil agrupa utilidades de bajo nivel de Windows: elevación,
// privilegios, perfiles de usuario, registro, ejecución oculta, mutex global,
// borrado forzado y VersionInfo.
package winutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"appguard/internal/config"
	"appguard/internal/safety"
	"appguard/internal/wpath"
)

// IsElevated indica si el proceso actual tiene privilegios de administrador.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// IsSystem indica si el proceso se ejecuta como LocalSystem.
func IsSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	return u.User.Sid.String() == "S-1-5-18"
}

// RelaunchElevated vuelve a lanzar el ejecutable actual con UAC ("runas").
func RelaunchElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(JoinArgs(args))
	dir, _ := windows.UTF16PtrFromString(cwd)
	return windows.ShellExecute(0, verb, file, params, dir, windows.SW_NORMAL)
}

// JoinArgs une argumentos aplicando el entrecomillado de Windows.
func JoinArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = syscall.EscapeArg(a)
	}
	return strings.Join(q, " ")
}

// EnablePrivileges activa privilegios en el token del proceso (los que no
// existan en el token se ignoran).
func EnablePrivileges(names ...string) error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return err
	}
	defer tok.Close()
	var firstErr error
	for _, n := range names {
		var luid windows.LUID
		p, _ := windows.UTF16PtrFromString(n)
		if err := windows.LookupPrivilegeValue(nil, p, &luid); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
		if err := windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// EnableAdminPrivileges activa los privilegios que usa AppGuard.
func EnableAdminPrivileges() {
	_ = EnablePrivileges("SeDebugPrivilege", "SeTakeOwnershipPrivilege", "SeRestorePrivilege", "SeBackupPrivilege", "SeSecurityPrivilege")
}

// Roots devuelve las rutas del sistema para las comprobaciones de seguridad.
func Roots() safety.Roots {
	sd := os.Getenv("SystemDrive")
	if sd == "" {
		sd = "C:"
	}
	r := safety.Roots{
		SystemDrive:     wpath.Norm(sd + `\`),
		SystemRoot:      wpath.Norm(envOr("SystemRoot", sd+`\Windows`)),
		ProgramFiles:    wpath.Norm(envOr("ProgramW6432", envOr("ProgramFiles", sd+`\Program Files`))),
		ProgramFilesX86: wpath.Norm(envOr("ProgramFiles(x86)", sd+`\Program Files (x86)`)),
		ProgramData:     wpath.Norm(envOr("ProgramData", sd+`\ProgramData`)),
		UsersDir:        wpath.Norm(UsersDir()),
		AppGuardDirs:    []string{config.InstallDir(), config.DataDir()},
	}
	for _, p := range Profiles() {
		r.Profiles = append(r.Profiles, p.Dir)
	}
	return r
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// ExpandEnv expande %VARIABLES% con las variables de entorno del proceso.
func ExpandEnv(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	out, err := registryExpand(s)
	if err != nil {
		return s
	}
	return out
}

func registryExpand(s string) (string, error) {
	src, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return s, err
	}
	n := uint32(len(s) + 260)
	for i := 0; i < 3; i++ {
		buf := make([]uint16, n)
		r, err := windows.ExpandEnvironmentStrings(src, &buf[0], n)
		if err != nil {
			return s, err
		}
		if r <= n {
			return windows.UTF16ToString(buf), nil
		}
		n = r
	}
	return s, errors.New("ExpandEnvironmentStrings: búfer insuficiente")
}

// Run ejecuta un programa oculto (sin ventana) y devuelve su salida.
func Run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("%s: tiempo de espera agotado", name)
	}
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// System32 devuelve la ruta de un binario de System32.
func System32(exe string) string {
	return wpath.Join(envOr("SystemRoot", `C:\Windows`), "System32", exe)
}

// PowerShell ejecuta un script con salida UTF-8.
func PowerShell(timeout time.Duration, script string) (string, error) {
	ps := wpath.Join(envOr("SystemRoot", `C:\Windows`), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	full := "$ProgressPreference='SilentlyContinue';[Console]::OutputEncoding=[Text.Encoding]::UTF8;" + script
	return Run(timeout, ps, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", full)
}

// RunInJob ejecuta una línea de comandos dentro de un Job Object, oculta,
// y espera a que terminen TODOS los procesos del job (los desinstaladores
// suelen copiarse a %TEMP% y relanzarse). Si se agota el tiempo, se mata el
// job completo. Devuelve el código de salida del proceso principal.
func RunInJob(cmdline string, timeout time.Duration) (uint32, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("CreateJobObject: %w", err)
	}
	defer windows.CloseHandle(job)
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	cl, err := windows.UTF16PtrFromString(cmdline)
	if err != nil {
		return 0, err
	}
	si := windows.StartupInfo{Flags: windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(nil, cl, nil, nil, false, flags, nil, nil, &si, &pi); err != nil {
		return 0, fmt.Errorf("CreateProcess: %w", err)
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		return 0, fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateJobObject(job, 1)
		return 0, fmt.Errorf("ResumeThread: %w", err)
	}
	deadline := time.Now().Add(timeout)
	for {
		var acct jobBasicAccounting
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&acct)), uint32(unsafe.Sizeof(acct)), nil)
		if err != nil || acct.ActiveProcesses == 0 {
			break
		}
		if time.Now().After(deadline) {
			_ = windows.TerminateJobObject(job, 1)
			var code uint32
			_ = windows.GetExitCodeProcess(pi.Process, &code)
			return code, fmt.Errorf("tiempo de espera agotado (%s); se finalizó el desinstalador", timeout)
		}
		time.Sleep(300 * time.Millisecond)
	}
	var code uint32
	_ = windows.GetExitCodeProcess(pi.Process, &code)
	return code, nil
}

type jobBasicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// GlobalMutex adquiere un mutex con nombre global (compartido entre el
// servicio y la TUI). Devuelve la función para liberarlo, que debe llamarse
// desde la misma goroutine (el hilo del SO queda fijado mientras se posee,
// porque los mutex de Windows pertenecen a un hilo).
func GlobalMutex(name string, wait time.Duration) (func(), error) {
	runtime.LockOSThread()
	release, err := globalMutex(name, wait)
	if err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		release()
		runtime.UnlockOSThread()
	}, nil
}

// MutexBusy indica si otro hilo o proceso posee ahora el mutex global.
func MutexBusy(name string) bool {
	n, _ := windows.UTF16PtrFromString(`Global\` + name)
	h, err := windows.OpenMutex(windows.SYNCHRONIZE|windows.MUTEX_MODIFY_STATE, false, n)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ev, _ := windows.WaitForSingleObject(h, 0)
	if ev == windows.WAIT_OBJECT_0 || ev == windows.WAIT_ABANDONED {
		_ = windows.ReleaseMutex(h)
		return false
	}
	return true
}

func globalMutex(name string, wait time.Duration) (func(), error) {
	sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;SY)(A;;GA;;;BA)")
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	n, _ := windows.UTF16PtrFromString(`Global\` + name)
	h, err := windows.CreateMutex(sa, false, n)
	if h == 0 {
		return nil, fmt.Errorf("CreateMutex: %w", err)
	}
	ev, err := windows.WaitForSingleObject(h, uint32(wait/time.Millisecond))
	switch ev {
	case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
		return func() {
			_ = windows.ReleaseMutex(h)
			_ = windows.CloseHandle(h)
		}, nil
	case uint32(windows.WAIT_TIMEOUT):
		windows.CloseHandle(h)
		return nil, errors.New("otra instancia de AppGuard está trabajando con este objetivo")
	}
	windows.CloseHandle(h)
	return nil, fmt.Errorf("WaitForSingleObject: %w", err)
}

// FileVersion devuelve CompanyName, ProductName y FileDescription de un exe.
func FileVersion(path string) (company, product, description string) {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return
	}
	langs := []string{}
	var tr *[2]uint16
	var trLen uint32
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&tr), &trLen) == nil && trLen >= 4 && tr != nil {
		langs = append(langs, fmt.Sprintf("%04x%04x", tr[0], tr[1]))
	}
	langs = append(langs, "040904b0", "040904e4", "000004b0", "0c0a04b0")
	get := func(name string) string {
		for _, l := range langs {
			var p *uint16
			var n uint32
			if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\StringFileInfo\`+l+`\`+name, unsafe.Pointer(&p), &n) == nil && p != nil && n > 0 {
				return strings.TrimSpace(windows.UTF16PtrToString(p))
			}
		}
		return ""
	}
	return get("CompanyName"), get("ProductName"), get("FileDescription")
}

// FileHint lee los primeros KB de un exe y devuelve marcas conocidas del
// instalador ("Nullsoft", "Inno Setup") para elegir los parámetros silenciosos.
func FileHint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 512*1024)
	n, _ := f.Read(buf)
	s := string(buf[:n])
	var hints []string
	for _, m := range []string{"Nullsoft", "NSIS", "Inno Setup", "InstallShield"} {
		if strings.Contains(s, m) {
			hints = append(hints, m)
		}
	}
	return strings.Join(hints, ",")
}

// ErrRestorePointSkipped indica que Windows no ha creado el punto de
// restauración porque ya hay uno de las últimas 24 horas (límite de Windows).
var ErrRestorePointSkipped = errors.New("Windows ya creó un punto de restauración en las últimas 24 horas y no permite otro todavía")

// CreateRestorePoint crea un punto de restauración del sistema. Falla si la
// Protección del sistema está desactivada en la unidad de Windows.
func CreateRestorePoint(desc string) error {
	desc = strings.ReplaceAll(desc, "'", "''")
	script := `$ErrorActionPreference='Stop';` +
		`function Last{(@(Get-ComputerRestorePoint -ErrorAction SilentlyContinue)|Measure-Object SequenceNumber -Maximum).Maximum};` +
		`$b=Last;` +
		`Checkpoint-Computer -Description '` + desc + `' -RestorePointType APPLICATION_UNINSTALL -WarningAction SilentlyContinue;` +
		`if((Last) -eq $b){exit 3}`
	out, err := PowerShell(5*time.Minute, script)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 3 {
			return ErrRestorePointSkipped
		}
		if strings.Contains(strings.ToLower(out), "disabled") || strings.Contains(strings.ToLower(out), "desactivad") {
			return errors.New("la Protección del sistema está desactivada en la unidad de Windows")
		}
		return err
	}
	return nil
}
