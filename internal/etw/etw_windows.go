//go:build windows

// Package etw avisa al instante de cada proceso que se crea en el equipo
// con Event Tracing for Windows (proveedor Microsoft-Windows-Kernel-Process),
// sin CGO y sin drivers. Necesita permisos de administrador (el servicio se
// ejecuta como LocalSystem).
//
// Así el vigilante no tiene que sondear la lista de procesos cada poco: el
// kernel le avisa en milisegundos y el sondeo queda como red de seguridad.
package etw

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SessionName es el nombre de la sesión ETW de AppGuard (visible con
// "logman query -ets").
const SessionName = "AppGuard-Process"

// Microsoft-Windows-Kernel-Process.
var kernelProcessGUID = windows.GUID{Data1: 0x22FB2CD6, Data2: 0x0E7B, Data3: 0x422B,
	Data4: [8]byte{0xA0, 0xC7, 0x2F, 0xAD, 0x1F, 0xD0, 0xE7, 0x16}}

const (
	keywordProcess    = 0x10 // WINEVENT_KEYWORD_PROCESS
	eventProcessStart = 1

	wnodeFlagTracedGUID = 0x00020000
	realTimeMode        = 0x00000100 // EVENT_TRACE_REAL_TIME_MODE
	useMsFlushTimer     = 0x00000010 // EVENT_TRACE_USE_MS_FLUSH_TIMER (FlushTimer en ms)
	controlStop         = 1          // EVENT_TRACE_CONTROL_STOP
	enableProvider      = 1          // EVENT_CONTROL_CODE_ENABLE_PROVIDER
	levelInformation    = 4

	processTraceModeRealTime    = 0x00000100
	processTraceModeEventRecord = 0x10000000

	invalidTraceHandle = ^uint64(0)

	// flushMs es cada cuánto se entregan los eventos aunque el búfer no esté
	// lleno: la latencia máxima del aviso.
	flushMs = 50
)

var (
	advapi32           = windows.NewLazySystemDLL("advapi32.dll")
	procStartTraceW    = advapi32.NewProc("StartTraceW")
	procControlTraceW  = advapi32.NewProc("ControlTraceW")
	procEnableTraceEx2 = advapi32.NewProc("EnableTraceEx2")
	procOpenTraceW     = advapi32.NewProc("OpenTraceW")
	procProcessTrace   = advapi32.NewProc("ProcessTrace")
	procCloseTrace     = advapi32.NewProc("CloseTrace")
)

// wnodeHeader y eventTraceProperties siguen la disposición de evntrace.h en
// 64 bits (x64 y ARM64).
type wnodeHeader struct {
	BufferSize        uint32
	ProviderID        uint32
	HistoricalContext uint64
	TimeStamp         int64
	GUID              windows.GUID
	ClientContext     uint32
	Flags             uint32
}

type eventTraceProperties struct {
	Wnode               wnodeHeader
	BufferSize          uint32
	MinimumBuffers      uint32
	MaximumBuffers      uint32
	MaximumFileSize     uint32
	LogFileMode         uint32
	FlushTimer          uint32
	EnableFlags         uint32
	AgeLimit            int32
	NumberOfBuffers     uint32
	FreeBuffers         uint32
	EventsLost          uint32
	BuffersWritten      uint32
	LogBuffersLost      uint32
	RealTimeBuffersLost uint32
	LoggerThreadID      uintptr
	LogFileNameOffset   uint32
	LoggerNameOffset    uint32
}

// eventTraceLogfile es EVENT_TRACE_LOGFILEW (448 bytes en 64 bits); los
// campos que no se usan van como bloques de bytes del mismo tamaño.
type eventTraceLogfile struct {
	LogFileName         *uint16
	LoggerName          *uint16
	CurrentTime         int64
	BuffersRead         uint32
	ProcessTraceMode    uint32
	CurrentEvent        [88]byte  // EVENT_TRACE
	LogfileHeader       [280]byte // TRACE_LOGFILE_HEADER
	BufferCallback      uintptr
	BufferSize          uint32
	Filled              uint32
	EventsLost          uint32
	EventRecordCallback uintptr
	IsKernelTrace       uint32
	Context             uintptr
}

// eventRecord es el principio de EVENT_RECORD (lo que se lee de cada evento).
type eventRecord struct {
	Size           uint16
	HeaderType     uint16
	Flags          uint16
	EventProperty  uint16
	ThreadID       uint32
	ProcessID      uint32
	TimeStamp      int64
	ProviderID     windows.GUID
	ID             uint16 // EventDescriptor
	Version        uint8
	Channel        uint8
	Level          uint8
	Opcode         uint8
	Task           uint16
	Keyword        uint64
	ProcessorTime  uint64
	ActivityID     windows.GUID
	BufferContext  uint32
	ExtendedCount  uint16
	UserDataLength uint16
	ExtendedData   uintptr
	UserData       unsafe.Pointer
	UserContext    uintptr
}

func init() {
	// Comprobación de la disposición en memoria (si no cuadra, ETW leería
	// basura): se compara con los tamaños de los encabezados de Windows.
	if unsafe.Sizeof(eventTraceLogfile{}) != 448 || unsafe.Sizeof(eventTraceProperties{}) != 120 ||
		unsafe.Offsetof(eventRecord{}.UserData) != 96 {
		panic("etw: disposición de estructuras inesperada para esta arquitectura")
	}
}

// ProcessStart es un proceso recién creado.
type ProcessStart struct {
	PID, ParentPID uint32
}

// Watcher es una sesión ETW en marcha.
type Watcher struct {
	session uint64
	trace   uint64
	props   []byte
	done    chan struct{}
	err     error
	events  atomic.Uint64
	closeMu sync.Once
}

// Solo puede haber un Watcher a la vez: el callback de ETW es global.
var (
	active   atomic.Pointer[func(ProcessStart)]
	callback = windows.NewCallback(onEvent)
)

func onEvent(rec *eventRecord) uintptr {
	if rec == nil || rec.ID != eventProcessStart || rec.ProviderID != kernelProcessGUID {
		return 0
	}
	f := active.Load()
	if f == nil || rec.UserData == nil || rec.UserDataLength < 4 {
		return 0
	}
	// ProcessStart: ProcessID (UInt32), CreateTime (FILETIME), ParentProcessID (UInt32)...
	ev := ProcessStart{PID: *(*uint32)(rec.UserData)}
	if rec.UserDataLength >= 16 {
		ev.ParentPID = *(*uint32)(unsafe.Add(rec.UserData, 12))
	}
	(*f)(ev)
	return 0
}

// newProps prepara EVENT_TRACE_PROPERTIES con espacio para el nombre.
func newProps() ([]byte, *eventTraceProperties) {
	name, _ := windows.UTF16FromString(SessionName)
	size := int(unsafe.Sizeof(eventTraceProperties{})) + len(name)*2 + 2
	buf := make([]byte, size)
	p := (*eventTraceProperties)(unsafe.Pointer(&buf[0]))
	p.Wnode.BufferSize = uint32(size)
	p.Wnode.Flags = wnodeFlagTracedGUID
	p.Wnode.ClientContext = 1 // QPC
	p.LoggerNameOffset = uint32(unsafe.Sizeof(eventTraceProperties{}))
	return buf, p
}

// stopSession detiene una sesión con nuestro nombre (por ejemplo, la que
// dejó una ejecución anterior que terminó mal).
func stopSession() {
	buf, p := newProps()
	name, _ := windows.UTF16PtrFromString(SessionName)
	_, _, _ = procControlTraceW.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(p)), controlStop)
	runtime.KeepAlive(buf)
}

// Start abre la sesión ETW y llama a onStart (desde un hilo de ETW, que no
// debe bloquearse) por cada proceso creado. Close la detiene.
func Start(onStart func(ProcessStart)) (*Watcher, error) {
	if onStart == nil {
		return nil, errors.New("etw: falta la función de aviso")
	}
	if !active.CompareAndSwap(nil, &onStart) {
		return nil, errors.New("etw: ya hay una sesión en marcha")
	}
	w := &Watcher{done: make(chan struct{})}
	f := func(ev ProcessStart) { w.events.Add(1); onStart(ev) }
	active.Store(&f)
	if err := w.start(); err != nil {
		active.Store(nil)
		return nil, err
	}
	return w, nil
}

func (w *Watcher) start() error {
	name, _ := windows.UTF16PtrFromString(SessionName)
	stopSession()
	buf, p := newProps()
	p.LogFileMode = realTimeMode | useMsFlushTimer
	p.FlushTimer = flushMs
	p.BufferSize = 64 // KB
	p.MinimumBuffers, p.MaximumBuffers = 4, 16
	var h uint64
	if r, _, _ := procStartTraceW.Call(uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(p))); r != 0 {
		return fmt.Errorf("StartTrace: %w", windows.Errno(r))
	}
	w.session, w.props = h, buf
	if r, _, _ := procEnableTraceEx2.Call(uintptr(h), uintptr(unsafe.Pointer(&kernelProcessGUID)), enableProvider,
		levelInformation, keywordProcess, 0, 0, 0); r != 0 {
		w.stop()
		return fmt.Errorf("EnableTraceEx2: %w", windows.Errno(r))
	}
	lf := eventTraceLogfile{
		LoggerName:          name,
		ProcessTraceMode:    processTraceModeRealTime | processTraceModeEventRecord,
		EventRecordCallback: callback,
	}
	r, _, _ := procOpenTraceW.Call(uintptr(unsafe.Pointer(&lf)))
	if uint64(r) == invalidTraceHandle {
		w.stop()
		return fmt.Errorf("OpenTrace: %w", windows.GetLastError())
	}
	w.trace = uint64(r)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(w.done)
		th := w.trace
		if r, _, _ := procProcessTrace.Call(uintptr(unsafe.Pointer(&th)), 1, 0, 0); r != 0 && windows.Errno(r) != windows.ERROR_CANCELLED {
			w.err = fmt.Errorf("ProcessTrace: %w", windows.Errno(r))
		}
	}()
	return nil
}

func (w *Watcher) stop() {
	if w.session == 0 {
		return
	}
	name, _ := windows.UTF16PtrFromString(SessionName)
	buf, p := newProps()
	_, _, _ = procControlTraceW.Call(uintptr(w.session), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(p)), controlStop)
	runtime.KeepAlive(buf)
	w.session = 0
}

// Done se cierra cuando la sesión termina (por Close o porque Windows la
// detuvo); Err dice por qué.
func (w *Watcher) Done() <-chan struct{} { return w.done }

// Err es el error con el que terminó la sesión, si lo hubo.
func (w *Watcher) Err() error {
	select {
	case <-w.done:
		return w.err
	default:
		return nil
	}
}

// Events es el número de procesos avisados desde que empezó.
func (w *Watcher) Events() uint64 { return w.events.Load() }

// Close detiene la sesión y espera a que termine.
func (w *Watcher) Close() error {
	w.closeMu.Do(func() {
		w.stop()
		if w.trace != 0 {
			_, _, _ = procCloseTrace.Call(uintptr(w.trace))
		}
		<-w.done
		active.Store(nil)
	})
	return w.err
}
