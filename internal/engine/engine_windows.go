//go:build windows

// Package engine es el vigilante en segundo plano que usa el servicio:
//
//   - registro por eventos (RegNotifyChangeKeyValue): Uninstall, Run, IFEO,
//     servicios, tareas y Appx; coste 0 % de CPU en reposo;
//   - carpetas por eventos (ReadDirectoryChangesW) sobre las carpetas padre de
//     las instalaciones;
//   - procesos: el kernel avisa de cada proceso nuevo por ETW
//     (Microsoft-Windows-Kernel-Process) y se revisa al instante con un
//     snapshot Toolhelp32 que solo analiza los PID nuevos; un sondeo cada 30 s
//     queda como red de seguridad. Si ETW no está disponible, se sondea cada
//     pollInterval (1,5 s por defecto), con "modo agresivo" (200 ms) tras una
//     detección para atrapar reaperturas;
//   - comprobación completa periódica como red de seguridad.
package engine

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"appguard/internal/block"
	"appguard/internal/config"
	"appguard/internal/discover"
	"appguard/internal/enforce"
	"appguard/internal/etw"
	"appguard/internal/events"
	"appguard/internal/logx"
	"appguard/internal/proc"
	"appguard/internal/rules"
	"appguard/internal/safety"
	"appguard/internal/winutil"
)

const (
	minEnforceGap  = 20 * time.Second
	officialBackof = 10 * time.Minute

	// etwSafetyNet: con ETW activo, sondeo de respaldo por si se perdiera
	// algún aviso; etwRetry: cada cuánto se reintenta ETW si se cae.
	etwSafetyNet = 30 * time.Second
	etwRetry     = 5 * time.Minute
)

type compiled struct {
	t    config.Target
	dirs []string // carpetas de instalación concretas
}

type matchInfo struct {
	target string
	proc   *proc.Proc
	fails  int
	last   time.Time
}

type request struct {
	id, reason string
}

// Engine es el vigilante.
type Engine struct {
	log    *logx.Logger
	events *events.Writer

	mu       sync.RWMutex
	cfg      *config.Config
	targets  []compiled
	roots    safety.Roots
	profiles []string

	stateMu   sync.Mutex
	state     *config.State
	dirty     bool
	deltas    []func(*config.State) // cambios aún no guardados en disco
	stateSeen time.Time             // modificación de state.json ya leída

	scanner         *proc.Scanner
	matched         map[uint32]*matchInfo
	resetMatched    atomic.Bool
	aggressiveUntil atomic.Int64

	reqCh      chan request
	scheduled  map[string]bool
	schedMu    sync.Mutex
	lastRun    map[string]time.Time
	officialAt map[string]time.Time

	regRebuild windows.Handle
	dirRebuild windows.Handle
	stopEv     windows.Handle
	regEvents  chan regKind
}

// New crea el motor.
func New(log *logx.Logger) *Engine {
	return &Engine{
		log:        log,
		events:     events.NewWriter(config.EventsPath(), 0),
		scanner:    proc.NewScanner(),
		matched:    map[uint32]*matchInfo{},
		reqCh:      make(chan request, 256),
		scheduled:  map[string]bool{},
		lastRun:    map[string]time.Time{},
		officialAt: map[string]time.Time{},
		regEvents:  make(chan regKind, 64),
		state:      config.LoadState(config.StatePath()),
		cfg:        config.Default(),
	}
}

// Run arranca el motor y bloquea hasta que se cancela ctx.
func (e *Engine) Run(ctx context.Context) error {
	winutil.EnableAdminPrivileges()
	var err error
	if e.stopEv, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		return err
	}
	if e.regRebuild, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		return err
	}
	if e.dirRebuild, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		return err
	}
	defer windows.CloseHandle(e.stopEv)
	defer windows.CloseHandle(e.regRebuild)
	defer windows.CloseHandle(e.dirRebuild)

	e.reloadConfig()
	e.log.Eventf(logx.Info, "AppGuard iniciado: %d objetivos activos", len(e.snapshotTargets()))

	var wg sync.WaitGroup
	run := func(f func(context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); f(ctx) }()
	}
	run(e.regLoop)
	run(e.regDebouncer)
	run(e.dirLoop)
	run(e.procLoop)
	run(e.worker)
	run(e.periodic)
	run(e.stateSaver)
	run(e.blockedLoop)
	e.requestAll("inicio del servicio")

	<-ctx.Done()
	_ = windows.SetEvent(e.stopEv)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		e.log.Warnf("algunas tareas no terminaron a tiempo al detener el servicio")
	}
	e.saveState()
	e.log.Eventf(logx.Info, "AppGuard detenido")
	return nil
}

// Reload vuelve a leer config.json (la TUI lo pide al guardar).
func (e *Engine) Reload() {
	e.log.Infof("recargando la configuración")
	e.reloadConfig()
	e.requestAll("configuración actualizada")
}

// SessionChanged se llama al iniciar/cerrar sesión un usuario: hay nuevos
// hives HKU y perfiles que vigilar.
func (e *Engine) SessionChanged() {
	e.reloadConfig()
	e.requestAll("inicio de sesión de usuario")
}

func (e *Engine) reloadConfig() {
	cfg, err := config.Load(config.ConfigPath())
	if err != nil {
		e.log.Errorf("no se pudo leer la configuración: %v (se mantiene la anterior)", err)
		return
	}
	env := discover.NewEnv()
	var cs []compiled
	for _, t := range cfg.Enabled() {
		c := compiled{t: t}
		for _, d := range t.InstallDirs {
			c.dirs = append(c.dirs, env.ExpandPath(d)...)
		}
		// Reglas inseguras (config editada a mano) se descartan.
		var ok []config.ProcessRule
		for _, r := range t.ProcessRules {
			if err := safety.ValidateRule(r, env.Roots); err != nil {
				e.log.Warnf("[%s] regla ignorada (%s): %v", t.DisplayName, r, err)
				continue
			}
			ok = append(ok, r)
		}
		c.t.ProcessRules = ok
		cs = append(cs, c)
	}
	e.mu.Lock()
	e.cfg = cfg
	e.targets = cs
	e.roots = env.Roots
	e.profiles = env.Profiles
	e.mu.Unlock()
	e.scanner.Reset()
	e.resetMatched.Store(true)
	if e.regRebuild != 0 {
		_ = windows.SetEvent(e.regRebuild)
		_ = windows.SetEvent(e.dirRebuild)
	}
}

func (e *Engine) snapshotTargets() []compiled {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]compiled(nil), e.targets...)
}

func (e *Engine) target(id string) (compiled, bool) {
	for _, c := range e.snapshotTargets() {
		if c.t.ID == id {
			return c, true
		}
	}
	return compiled{}, false
}

func (e *Engine) interval(base, aggressive int) time.Duration {
	if time.Now().UnixNano() < e.aggressiveUntil.Load() {
		return time.Duration(aggressive) * time.Millisecond
	}
	return time.Duration(base) * time.Millisecond
}

// ---------------------------------------------------------------------------
// Procesos

// procLoop revisa los procesos nuevos: al instante cuando ETW avisa de uno
// y, además, cada cierto tiempo como respaldo (o como único método si ETW no
// está disponible).
func (e *Engine) procLoop(ctx context.Context) {
	wake := make(chan struct{}, 1)
	var w *etw.Watcher
	var retryAt time.Time
	startETW := func() {
		var err error
		w, err = etw.Start(func(etw.ProcessStart) {
			select {
			case wake <- struct{}{}: // los avisos seguidos se agrupan en una revisión
			default:
			}
		})
		if err != nil {
			w, retryAt = nil, time.Now().Add(etwRetry)
			e.log.Warnf("sin avisos del kernel (ETW) para los procesos nuevos: %v; se revisarán por sondeo", err)
			return
		}
		retryAt = time.Time{}
		e.log.Infof("procesos nuevos: avisos del kernel (ETW) activos")
	}
	startETW()
	defer func() {
		if w != nil {
			_ = w.Close()
		}
	}()
	for {
		e.mu.RLock()
		cfg := e.cfg
		e.mu.RUnlock()
		e.scanOnce()
		d := e.interval(cfg.PollIntervalMs, cfg.AggressiveIntervalMs)
		var stopped <-chan struct{}
		if w != nil {
			d, stopped = etwSafetyNet, w.Done()
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-stopped:
			err := w.Close()
			w, retryAt = nil, time.Now().Add(etwRetry)
			e.log.Warnf("los avisos del kernel (ETW) se han detenido (%v); se revisará por sondeo y se reintentará", err)
		case <-time.After(d):
		}
		if w == nil && !retryAt.IsZero() && time.Now().After(retryAt) {
			startETW()
		}
	}
}

func (e *Engine) scanOnce() {
	targets := e.snapshotTargets()
	if len(targets) == 0 {
		return
	}
	if e.resetMatched.Swap(false) {
		e.matched = map[uint32]*matchInfo{}
	}
	all, fresh, err := e.scanner.Scan()
	if err != nil {
		e.log.Warnf("no se pudo enumerar procesos: %v", err)
		return
	}
	alive := make(map[uint32]bool, len(all))
	for _, p := range all {
		alive[p.PID] = true
	}
	for pid := range e.matched {
		if !alive[pid] {
			delete(e.matched, pid)
		}
	}
	for _, p := range fresh {
		if safety.IsCritical(p.Name) {
			continue
		}
		for _, c := range targets {
			if rules.MatchAny(c.t.ProcessRules, p) || (len(c.dirs) > 0 && proc.InDirs(p, c.dirs)) {
				e.matched[p.PID] = &matchInfo{target: c.t.ID, proc: p}
				break
			}
		}
	}
	if len(e.matched) == 0 {
		return
	}
	byTarget := map[string][]*proc.Proc{}
	now := time.Now()
	for _, m := range e.matched {
		if m.fails >= 3 && now.Sub(m.last) < 30*time.Second {
			continue
		}
		m.last = now
		byTarget[m.target] = append(byTarget[m.target], m.proc)
	}
	e.mu.RLock()
	aggr := time.Duration(e.cfg.AggressiveSeconds) * time.Second
	e.mu.RUnlock()
	for id, ps := range byTarget {
		c, ok := e.target(id)
		if !ok {
			continue
		}
		if winutil.MutexBusy(enforce.MutexName(id)) {
			continue // hay una desinstalación en curso (servicio o TUI)
		}
		victims := append(ps, proc.Descendants(all, ps)...)
		res := proc.Kill(victims)
		if len(res.Killed) > 0 {
			e.log.Eventf(logx.Warn, "[%s] procesos finalizados: %s", c.t.DisplayName, strings.Join(res.Killed, ", "))
			e.emit(events.Event{Kind: events.KindKill, TargetID: id, Target: c.t.DisplayName,
				Detail: strings.Join(uniqueNames(res.Killed), ", "), Count: len(res.Killed)})
			e.aggressiveUntil.Store(time.Now().Add(aggr).UnixNano())
			n, now := len(res.Killed), time.Now()
			e.mutate(id, func(st *config.TargetState) {
				st.Kills += n
				st.LastDetected = now
			})
		}
		for _, p := range ps {
			if m := e.matched[p.PID]; m != nil {
				m.fails++
				if m.fails == 3 {
					e.log.Warnf("[%s] %s (%d) se resiste a finalizar; se reintentará cada 30 s", c.t.DisplayName, p.Name, p.PID)
				}
			}
		}
		for _, f := range res.Failed {
			e.log.Debugf("[%s] fallo al finalizar %s", c.t.DisplayName, f)
		}
		if c.t.Action == config.ActionRemove || c.t.CutPersistence || c.t.BlockIFEO {
			e.request(id, "proceso en ejecución detectado")
		}
	}
}

// ---------------------------------------------------------------------------
// Cola de aplicación

func (e *Engine) request(id, reason string) {
	select {
	case e.reqCh <- request{id, reason}:
	default: // cola llena: la comprobación periódica lo cubrirá
	}
}

func (e *Engine) requestAll(reason string) {
	for _, c := range e.snapshotTargets() {
		e.request(c.t.ID, reason)
	}
}

func (e *Engine) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-e.reqCh:
			if wait := minEnforceGap - time.Since(e.lastRun[r.id]); wait > 0 {
				e.schedMu.Lock()
				if !e.scheduled[r.id] {
					e.scheduled[r.id] = true
					time.AfterFunc(wait, func() {
						e.schedMu.Lock()
						delete(e.scheduled, r.id)
						e.schedMu.Unlock()
						e.request(r.id, r.reason)
					})
				}
				e.schedMu.Unlock()
				continue
			}
			e.handle(r)
		}
	}
}

var procGetTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

func bootTime() time.Time {
	ms, _, _ := procGetTickCount64.Call()
	return time.Now().Add(-time.Duration(ms) * time.Millisecond)
}

func (e *Engine) handle(r request) {
	c, ok := e.target(r.id)
	if !ok {
		return
	}
	t := c.t
	env := discover.NewEnv()
	pl := discover.BuildPlan(t, env)
	all, _ := proc.Snapshot()
	running := enforce.MatchProcs(all, t, pl.InstallDirs)
	ev := pl.Evidence(running)
	needIFEO := false
	if t.BlockIFEO {
		for _, n := range pl.IFEONames {
			if !block.IFEOIntact(n) {
				needIFEO = true
				break
			}
		}
	}
	e.stateMu.Lock()
	st := e.state.Get(t.ID)
	lastEnforce, pending := st.LastEnforce, len(st.PendingReboot)
	e.stateMu.Unlock()
	if len(ev) > 0 && pending > 0 && lastEnforce.After(bootTime()) && onlyFolders(ev) {
		e.log.Debugf("[%s] solo quedan carpetas pendientes de reinicio", t.DisplayName)
		ev = nil
	}
	if len(ev) == 0 && !needIFEO {
		e.log.Debugf("[%s] sin rastros (%s)", t.DisplayName, r.reason)
		return
	}
	if len(ev) > 0 {
		e.log.Eventf(logx.Warn, "[%s] detectado (%s): %s", t.DisplayName, r.reason, strings.Join(ev, "; "))
	}
	opts := enforce.Options{
		Reason:       r.reason,
		Log:          e.log,
		SkipOfficial: time.Since(e.officialAt[t.ID]) < officialBackof,
	}
	rep := enforce.Enforce(t, opts)
	if traces := nonProcess(ev); len(traces) > 0 {
		e.emit(events.Event{Kind: events.KindRemoved, TargetID: t.ID, Target: t.DisplayName,
			Detail: strings.Join(traces, "; "), Count: len(traces)})
	} else if len(rep.Killed) > 0 {
		e.emit(events.Event{Kind: events.KindKill, TargetID: t.ID, Target: t.DisplayName,
			Detail: strings.Join(uniqueNames(rep.Killed), ", "), Count: len(rep.Killed)})
	}
	now := time.Now()
	e.lastRun[t.ID] = now
	if rep.OfficialRan {
		e.officialAt[t.ID] = now
	}
	e.mutate(t.ID, func(st *config.TargetState) { RecordEnforce(st, now, ev, rep) })
	e.saveState()
}

// RecordEnforce anota en el estado una aplicación (del servicio o de la
// interfaz): evidencia, procesos finalizados, pendientes y errores.
func RecordEnforce(st *config.TargetState, now time.Time, evidence []string, rep *enforce.Report) {
	st.LastEnforce = now
	if len(evidence) > 0 || len(rep.Killed) > 0 {
		st.LastDetected = now
	}
	if len(evidence) > 0 {
		st.LastEvidence = evidence
	}
	st.Enforcements++
	st.Kills += len(rep.Killed)
	if rep.OfficialRan {
		st.LastOfficial = now
	}
	if len(rep.Pending) > 0 {
		st.PendingReboot = rep.Pending
	} else if len(rep.Remaining) == 0 {
		st.PendingReboot = nil
	}
	st.LastError = strings.Join(rep.Errors, " | ")
	st.LastEnforceNotes = rep.Remaining
}

// mutate cambia el estado de un objetivo en memoria y anota el cambio para
// aplicarlo sobre state.json al guardar (sin pisar lo que haya escrito la
// interfaz mientras tanto).
func (e *Engine) mutate(id string, f func(*config.TargetState)) {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	f(e.state.Get(id))
	e.deltas = append(e.deltas, func(s *config.State) { f(s.Get(id)) })
	e.dirty = true
}

// emit publica un evento para el agente de avisos (sin bloquear el motor).
// Emit publica un evento para la bandeja y la interfaz (lo usa también el
// actualizador del servicio).
func (e *Engine) Emit(ev events.Event) { e.emit(ev) }

func (e *Engine) emit(ev events.Event) {
	if err := e.events.Append(ev); err != nil {
		e.log.Debugf("no se pudo escribir el evento: %v", err)
	}
}

// uniqueNames reduce "foo.exe (123)" a nombres de exe sin repetir.
func uniqueNames(killed []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range killed {
		n := k
		if i := strings.Index(n, " ("); i > 0 {
			n = n[:i]
		}
		if !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			out = append(out, n)
		}
	}
	return out
}

// nonProcess devuelve los rastros que no son procesos en ejecución.
func nonProcess(ev []string) []string {
	var out []string
	for _, x := range ev {
		if !strings.HasPrefix(x, "proceso ") {
			out = append(out, x)
		}
	}
	return out
}

func onlyFolders(ev []string) bool {
	for _, x := range ev {
		if !strings.HasPrefix(x, "carpeta ") {
			return false
		}
	}
	return true
}

func (e *Engine) periodic(ctx context.Context) {
	for {
		e.mu.RLock()
		every := time.Duration(e.cfg.FullCheckMinutes) * time.Minute
		e.mu.RUnlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
			e.requestAll("comprobación periódica")
		}
	}
}

// blockedLoop cuenta las aperturas impedidas por el bloqueo por nombre
// (IFEO). La app ni llega a arrancar: quien escribe blocked.log es el
// "appguard blocked" que Windows lanza en su lugar, así que el servicio no ve
// ningún proceso y sin esto no anotaría nada.
func (e *Engine) blockedLoop(ctx context.Context) {
	// Se lee desde el principio: la primera pasada recupera lo que pasó con
	// el servicio parado (solo lo posterior a lo ya anotado de cada app).
	tail := events.NewTailer(config.BlockedLogPath(), false)
	catchUp := true
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if lines, err := tail.Poll(); err == nil {
			if len(lines) > 0 {
				e.countBlocked(lines, catchUp)
			}
			catchUp = false
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// countBlocked anota en cada app las aperturas bloqueadas de esas líneas.
// Con catchUp se saltan las que ya estaban anotadas (no son posteriores a la
// última apertura bloqueada registrada de esa app).
func (e *Engine) countBlocked(lines []string, catchUp bool) {
	known := map[string]time.Time{}
	if catchUp {
		e.stateMu.Lock()
		for id, st := range e.state.Targets {
			known[id] = st.LastBlocked
		}
		e.stateMu.Unlock()
	}
	byExe := map[string]compiled{}
	for _, c := range e.snapshotTargets() {
		for _, n := range c.t.IFEONames {
			byExe[strings.ToLower(n)] = c
		}
	}
	for _, l := range lines {
		ev, ok := events.ParseBlocked(l)
		if !ok {
			continue
		}
		c, ok := byExe[strings.ToLower(ev.Detail)]
		if !ok {
			continue
		}
		at := ev.Time
		if catchUp && !at.After(known[c.t.ID]) {
			continue
		}
		e.log.Debugf("[%s] se impidió abrir %s", c.t.DisplayName, ev.Detail)
		e.mutate(c.t.ID, func(st *config.TargetState) {
			st.Blocked++
			if at.After(st.LastBlocked) {
				st.LastBlocked = at
			}
		})
	}
}

func (e *Engine) stateSaver(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.saveState()
		}
	}
}

func (e *Engine) saveState() {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	path := config.StatePath()
	if !e.dirty {
		// Recoge lo que haya anotado la interfaz (aplicaciones manuales).
		if st, err := os.Stat(path); err == nil && st.ModTime().After(e.stateSeen) {
			e.state = config.LoadState(path)
			e.stateSeen = st.ModTime()
		}
		return
	}
	// Se conserva solo el estado de objetivos existentes.
	ids := map[string]bool{}
	for _, c := range e.snapshotTargets() {
		ids[c.t.ID] = true
	}
	if cfg, err := config.Load(config.ConfigPath()); err == nil {
		for _, t := range cfg.Targets { // incluye las recién guardadas por la interfaz
			ids[t.ID] = true
		}
	}
	deltas := e.deltas
	s, err := config.UpdateState(path, func(s *config.State) {
		for _, d := range deltas {
			d(s)
		}
		for id := range s.Targets {
			if !ids[id] {
				delete(s.Targets, id)
			}
		}
	})
	if err != nil {
		e.log.Warnf("no se pudo guardar el estado: %v", err)
		return
	}
	e.state, e.deltas, e.dirty = s, nil, false
	if st, err := os.Stat(path); err == nil {
		e.stateSeen = st.ModTime()
	}
}
