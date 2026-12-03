package core

import (
	"sort"

	"appguard/internal/events"
	"appguard/internal/logx"
)

// MergeEvents añade a los eventos del servicio los intentos de ejecución
// bloqueados (blocked.log) y devuelve los n más recientes en orden.
func MergeEvents(evs []events.Event, blockedLog string, n int) []events.Event {
	if lines, err := logx.Tail(blockedLog, n); err == nil {
		for _, l := range lines {
			if e, ok := events.ParseBlocked(l); ok {
				evs = append(evs, e)
			}
		}
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].Time.Before(evs[j].Time) })
	if len(evs) > n {
		evs = evs[len(evs)-n:]
	}
	return evs
}
