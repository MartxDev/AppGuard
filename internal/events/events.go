// Package events es el canal por el que el servicio cuenta lo que hace a las
// interfaces (agente de la bandeja y GUI): un archivo JSON Lines que solo
// escribe el servicio y que los demás leen de forma incremental. Es código
// puro, sin dependencias de Windows, para poder probarlo en cualquier SO.
package events

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Kind es el tipo de evento.
type Kind string

const (
	// KindKill: el servicio finalizó procesos de una app vigilada.
	KindKill Kind = "kill"
	// KindBlocked: Windows intentó abrir un ejecutable bloqueado (IFEO).
	KindBlocked Kind = "blocked"
	// KindRemoved: se detectó una reinstalación o restos y se eliminaron.
	KindRemoved Kind = "removed"
	// KindUpdateAvailable: hay una versión nueva de AppGuard (Detail = versión).
	KindUpdateAvailable Kind = "update"
	// KindUpdated: AppGuard se ha actualizado (Detail = versión instalada).
	KindUpdated Kind = "updated"
)

// IsUpdate indica si el evento es sobre las actualizaciones de AppGuard.
func (k Kind) IsUpdate() bool { return k == KindUpdateAvailable || k == KindUpdated }

// Event es una línea de events.jsonl.
type Event struct {
	Time     time.Time `json:"t"`
	Kind     Kind      `json:"k"`
	TargetID string    `json:"id,omitempty"`
	Target   string    `json:"target,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Count    int       `json:"n,omitempty"`
}

// Title es el título corto para una notificación.
func (e Event) Title() string {
	name := e.Target
	if name == "" {
		name = "Una app vigilada"
	}
	switch e.Kind {
	case KindKill:
		return name + " se ha bloqueado"
	case KindBlocked:
		return "Ejecución bloqueada"
	case KindRemoved:
		return name + " se ha eliminado de nuevo"
	case KindUpdateAvailable:
		return "Hay una versión nueva de AppGuard"
	case KindUpdated:
		return "AppGuard se ha actualizado"
	}
	return "AppGuard"
}

// Body es el texto de la notificación.
func (e Event) Body() string {
	n := e.Count
	if n < 1 {
		n = 1
	}
	switch e.Kind {
	case KindKill:
		if n == 1 {
			return clip("Se finalizó un proceso: "+e.Detail, 200)
		}
		return clip(fmt.Sprintf("Se finalizaron %d procesos: %s", n, e.Detail), 200)
	case KindBlocked:
		what := e.Detail
		if e.Target != "" && !strings.EqualFold(e.Target, what) {
			what = e.Target + " (" + e.Detail + ")"
		}
		if n == 1 {
			return clip("Se impidió abrir "+what+".", 200)
		}
		return clip(fmt.Sprintf("Se impidió abrir %s (%d intentos).", what, n), 200)
	case KindRemoved:
		return clip("Se detectó de nuevo en el equipo y se eliminó: "+e.Detail, 200)
	case KindUpdateAvailable:
		return clip("La versión "+e.Detail+" está disponible. Haz clic para actualizar.", 200)
	case KindUpdated:
		return clip("Ahora tienes la versión "+e.Detail+".", 200)
	}
	return clip(e.Detail, 200)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// ---------------------------------------------------------------------------
// Escritura (solo el servicio)

// Writer añade eventos a un archivo con rotación por tamaño. Es seguro para
// usar desde varias goroutines.
type Writer struct {
	mu      sync.Mutex
	path    string
	maxSize int64
}

// NewWriter crea un escritor. maxSize<=0 usa 512 KiB.
func NewWriter(path string, maxSize int64) *Writer {
	if maxSize <= 0 {
		maxSize = 512 << 10
	}
	return &Writer{path: path, maxSize: maxSize}
}

// Append escribe un evento. Una sola escritura por línea: los lectores nunca
// ven una línea a medias salvo mientras se escribe (y la ignoran).
func (w *Writer) Append(e Event) error {
	if w == nil {
		return nil
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	if st, err := os.Stat(w.path); err == nil && st.Size()+int64(len(b)) > w.maxSize {
		_ = os.Remove(w.path + ".1")
		_ = os.Rename(w.path, w.path+".1")
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Parse lee una línea de events.jsonl.
func Parse(line string) (Event, bool) {
	var e Event
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || json.Unmarshal([]byte(line), &e) != nil || e.Kind == "" {
		return Event{}, false
	}
	return e, true
}

// ParseBlocked lee una línea de blocked.log, que escribe "appguard blocked"
// cuando Windows intenta abrir un exe bloqueado por IFEO:
//
//	2024-05-01 10:00:00 bloqueado C:\Foo\foo.exe --arg (usuario PC\ana)
func ParseBlocked(line string) (Event, bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if len(line) < 20 {
		return Event{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", line[:19], time.Local)
	if err != nil {
		return Event{}, false
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(line[19:]), "bloqueado ")
	if !ok {
		return Event{}, false
	}
	if i := strings.LastIndex(rest, " (usuario "); i >= 0 {
		rest = rest[:i]
	}
	exe := ExeFromCommand(rest)
	if exe == "" {
		return Event{}, false
	}
	return Event{Time: t, Kind: KindBlocked, Detail: exe, Count: 1}, true
}

// ExeFromCommand devuelve el nombre del exe de una línea de comandos.
func ExeFromCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	var path string
	if strings.HasPrefix(cmd, `"`) {
		end := strings.Index(cmd[1:], `"`)
		if end < 0 {
			path = cmd[1:]
		} else {
			path = cmd[1 : end+1]
		}
	} else {
		// Sin comillas: hasta el primer ".exe" (las rutas pueden tener espacios).
		low := strings.ToLower(cmd)
		if i := strings.Index(low, ".exe"); i >= 0 {
			path = cmd[:i+4]
		} else if f := strings.Fields(cmd); len(f) > 0 {
			path = f[0]
		}
	}
	if i := strings.LastIndexAny(path, `\/`); i >= 0 {
		path = path[i+1:]
	}
	return path
}

// ---------------------------------------------------------------------------
// Lectura incremental (agente y GUI)

// Tailer devuelve las líneas nuevas de un archivo que crece. Detecta la
// rotación (el archivo encoge) y vuelve a empezar desde el principio.
type Tailer struct {
	path    string
	off     int64
	partial []byte
	primed  bool
	fromEnd bool
}

// NewTailer crea un lector. Con fromEnd=true ignora lo que ya hubiera en el
// archivo al empezar (para no repetir avisos antiguos).
func NewTailer(path string, fromEnd bool) *Tailer {
	return &Tailer{path: path, fromEnd: fromEnd}
}

const maxChunk = 1 << 20

// Poll devuelve las líneas completas añadidas desde la última llamada.
func (t *Tailer) Poll() ([]string, error) {
	st, err := os.Stat(t.path)
	if errors.Is(err, os.ErrNotExist) {
		t.off, t.partial, t.primed = 0, nil, true
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if !t.primed {
		t.primed = true
		if t.fromEnd {
			t.off = size
			return nil, nil
		}
	}
	if size < t.off { // rotado o truncado
		t.off, t.partial = 0, nil
	}
	if size == t.off {
		return nil, nil
	}
	f, err := os.Open(t.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	start := t.off
	if size-start > maxChunk { // muy atrasado: solo lo último
		start, t.partial = size-maxChunk, nil
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, size-start))
	if err != nil {
		return nil, err
	}
	t.off = start + int64(len(buf))
	data := append(t.partial, buf...)
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 {
		t.partial = append([]byte(nil), data...)
		return nil, nil
	}
	t.partial = append([]byte(nil), data[last+1:]...)
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data[:last+1]))
	sc.Buffer(make([]byte, 64*1024), maxChunk)
	for sc.Scan() {
		if l := strings.TrimRight(sc.Text(), "\r"); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// Recent devuelve los últimos n eventos de events.jsonl (y su .1 si hace
// falta), del más antiguo al más reciente.
func Recent(path string, n int) []Event {
	var out []Event
	for _, p := range []string{path + ".1", path} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if e, ok := Parse(l); ok {
				out = append(out, e)
			}
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// ---------------------------------------------------------------------------
// Agrupación anti-spam

// Batcher agrupa eventos para no saturar al usuario de avisos: el primero de
// cada app sale tras una breve espera (para juntar ráfagas) y los siguientes
// se acumulan hasta que pasa el periodo de enfriamiento.
type Batcher struct {
	Gather   time.Duration // espera para juntar una ráfaga
	Cooldown time.Duration // mínimo entre avisos de la misma app y tipo

	pend map[string]*pending
	last map[string]time.Time
}

type pending struct {
	ev    Event
	since time.Time
	names []string
}

// NewBatcher crea un agrupador con los tiempos dados.
func NewBatcher(gather, cooldown time.Duration) *Batcher {
	return &Batcher{Gather: gather, Cooldown: cooldown, pend: map[string]*pending{}, last: map[string]time.Time{}}
}

func key(e Event) string {
	id := e.TargetID
	if id == "" {
		id = strings.ToLower(e.Target + "|" + e.Detail)
		if e.Target != "" {
			id = strings.ToLower(e.Target)
		}
	}
	return string(e.Kind) + "|" + id
}

// Add incorpora un evento.
func (b *Batcher) Add(e Event, now time.Time) {
	if e.Count < 1 {
		e.Count = 1
	}
	k := key(e)
	p := b.pend[k]
	if p == nil {
		p = &pending{ev: e, since: now}
		b.pend[k] = p
	} else {
		p.ev.Count += e.Count
		p.ev.Time = e.Time
	}
	for _, n := range strings.Split(e.Detail, ", ") {
		if n = strings.TrimSpace(n); n != "" && !containsFold(p.names, n) {
			p.names = append(p.names, n)
		}
	}
}

func containsFold(ss []string, s string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// Due devuelve los avisos que toca mostrar ya.
func (b *Batcher) Due(now time.Time) []Event {
	var out []Event
	for k, p := range b.pend {
		ready := now.Sub(p.since) >= b.Gather && now.Sub(b.last[k]) >= b.Cooldown
		if !ready {
			continue
		}
		ev := p.ev
		if len(p.names) > 0 {
			names := p.names
			if len(names) > 4 {
				names = append(append([]string{}, names[:4]...), fmt.Sprintf("y %d más", len(p.names)-4))
			}
			ev.Detail = strings.Join(names, ", ")
		}
		out = append(out, ev)
		b.last[k] = now
		delete(b.pend, k)
	}
	return out
}

// Pending indica si hay eventos esperando.
func (b *Batcher) Pending() bool { return len(b.pend) > 0 }
