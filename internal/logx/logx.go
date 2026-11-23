// Package logx es un logger sencillo con rotación por tamaño, salida opcional
// a consola, al Visor de eventos y a "sinks" (la TUI los usa para mostrar el
// progreso en directo). Todos los métodos aceptan un *Logger nil.
package logx

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Level es el nivel de un mensaje.
type Level int

const (
	Debug Level = iota
	Info
	Warn
	Error
)

func (l Level) String() string {
	return [...]string{"DEBUG", "INFO", "AVISO", "ERROR"}[l]
}

// Entry es un mensaje de log.
type Entry struct {
	Time  time.Time
	Level Level
	Msg   string
}

// Format devuelve la línea tal como se escribe en el archivo.
func (e Entry) Format() string {
	return fmt.Sprintf("%s [%s] %s", e.Time.Format("2006-01-02 15:04:05.000"), e.Level, e.Msg)
}

// Sink recibe cada mensaje.
type Sink func(Entry)

// EventSink es el Visor de eventos de Windows (svc/eventlog.Log lo cumple).
type EventSink interface {
	Info(eid uint32, msg string) error
	Warning(eid uint32, msg string) error
	Error(eid uint32, msg string) error
}

// Logger escribe en archivo con rotación.
type Logger struct {
	mu       sync.Mutex
	path     string
	f        *os.File
	size     int64
	maxSize  int64
	keep     int
	minLevel Level
	console  io.Writer
	event    EventSink
	sinks    map[int]Sink
	nextID   int
}

// New crea un logger. Si path es "" no escribe en archivo.
func New(path string) *Logger {
	return &Logger{path: path, maxSize: 5 << 20, keep: 3, minLevel: Info, sinks: map[int]Sink{}}
}

// SetConsole duplica la salida en w (por ejemplo os.Stderr).
func (l *Logger) SetConsole(w io.Writer) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.console = w
	l.mu.Unlock()
}

// SetEventSink activa el envío de eventos importantes al Visor de eventos.
func (l *Logger) SetEventSink(e EventSink) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.event = e
	l.mu.Unlock()
}

// SetLevel cambia el nivel mínimo registrado.
func (l *Logger) SetLevel(lv Level) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.minLevel = lv
	l.mu.Unlock()
}

// AddSink registra un receptor y devuelve la función para quitarlo.
func (l *Logger) AddSink(s Sink) func() {
	if l == nil {
		return func() {}
	}
	l.mu.Lock()
	id := l.nextID
	l.nextID++
	l.sinks[id] = s
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		delete(l.sinks, id)
		l.mu.Unlock()
	}
}

func (l *Logger) open() {
	if l.f != nil || l.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(l.path), 0o755)
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	if st, err := f.Stat(); err == nil {
		l.size = st.Size()
	}
	l.f = f
}

func (l *Logger) rotate() {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
	for i := l.keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", l.path, i), fmt.Sprintf("%s.%d", l.path, i+1))
	}
	_ = os.Rename(l.path, l.path+".1")
	l.size = 0
	l.open()
}

func (l *Logger) log(lv Level, toEvent bool, format string, args ...any) {
	if l == nil {
		return
	}
	e := Entry{Time: time.Now(), Level: lv, Msg: fmt.Sprintf(format, args...)}
	l.mu.Lock()
	if lv < l.minLevel {
		l.mu.Unlock()
		return
	}
	line := e.Format() + "\r\n"
	l.open()
	if l.f != nil {
		n, _ := l.f.WriteString(line)
		l.size += int64(n)
		if l.size > l.maxSize {
			l.rotate()
		}
	}
	if l.console != nil {
		fmt.Fprint(l.console, line)
	}
	ev := l.event
	sinks := make([]Sink, 0, len(l.sinks))
	for _, s := range l.sinks {
		sinks = append(sinks, s)
	}
	l.mu.Unlock()
	if toEvent && ev != nil {
		switch lv {
		case Error:
			_ = ev.Error(3, e.Msg)
		case Warn:
			_ = ev.Warning(2, e.Msg)
		default:
			_ = ev.Info(1, e.Msg)
		}
	}
	for _, s := range sinks {
		s(e)
	}
}

func (l *Logger) Debugf(format string, args ...any) { l.log(Debug, false, format, args...) }
func (l *Logger) Infof(format string, args ...any)  { l.log(Info, false, format, args...) }
func (l *Logger) Warnf(format string, args ...any)  { l.log(Warn, false, format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.log(Error, false, format, args...) }

// Eventf registra y además lo envía al Visor de eventos.
func (l *Logger) Eventf(lv Level, format string, args ...any) { l.log(lv, true, format, args...) }

// Close cierra el archivo.
func (l *Logger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// Tail devuelve las últimas n líneas de un archivo de log.
func Tail(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const maxRead = 1 << 20
	off := st.Size() - maxRead
	if off < 0 {
		off = 0
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		lines = append(lines, strings.TrimRight(sc.Text(), "\r"))
	}
	if off > 0 && len(lines) > 0 {
		lines = lines[1:] // la primera puede estar cortada
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, sc.Err()
}
