package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// TargetState guarda lo que ha pasado con cada objetivo.
type TargetState struct {
	LastDetected     time.Time `json:"lastDetected,omitempty"`
	LastEnforce      time.Time `json:"lastEnforce,omitempty"`
	LastOfficial     time.Time `json:"lastOfficialUninstall,omitempty"`
	Kills            int       `json:"kills"`
	Enforcements     int       `json:"enforcements"`
	PendingReboot    []string  `json:"pendingReboot,omitempty"`
	LastEvidence     []string  `json:"lastEvidence,omitempty"`
	LastError        string    `json:"lastError,omitempty"`
	LastEnforceNotes []string  `json:"lastEnforceNotes,omitempty"`
	// Blocked cuenta las aperturas impedidas por el bloqueo por nombre (IFEO):
	// la app ni llega a arrancar, así que no hay procesos que finalizar.
	Blocked     int       `json:"blocked,omitempty"`
	LastBlocked time.Time `json:"lastBlocked,omitempty"`
}

// LastActivity es lo último que se detectó de la app (proceso, restos o un
// intento de abrirla).
func (t *TargetState) LastActivity() time.Time {
	if t == nil {
		return time.Time{}
	}
	if t.LastBlocked.After(t.LastDetected) {
		return t.LastBlocked
	}
	return t.LastDetected
}

// State es el contenido de state.json.
type State struct {
	Updated time.Time               `json:"updated"`
	Targets map[string]*TargetState `json:"targets"`
}

// Get devuelve (creando si hace falta) el estado de un objetivo.
func (s *State) Get(id string) *TargetState {
	if s.Targets == nil {
		s.Targets = map[string]*TargetState{}
	}
	ts, ok := s.Targets[id]
	if !ok {
		ts = &TargetState{}
		s.Targets[id] = ts
	}
	return ts
}

// LoadState lee state.json (vacío si no existe o está dañado).
func LoadState(path string) *State {
	s := &State{Targets: map[string]*TargetState{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if json.Unmarshal(b, s) != nil || s.Targets == nil {
		return &State{Targets: map[string]*TargetState{}}
	}
	return s
}

// SaveState guarda state.json de forma atómica.
func SaveState(path string, s *State) error {
	if s == nil {
		return errors.New("estado nil")
	}
	s.Updated = time.Now()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, b)
}

// UpdateState lee state.json, aplica fn y lo guarda, con un bloqueo entre
// procesos: el servicio y la interfaz pueden anotar a la vez sin pisarse.
// Devuelve el estado resultante.
func UpdateState(path string, fn func(*State)) (*State, error) {
	unlock, err := lockFile(path, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("no se pudo bloquear el estado: %w", err)
	}
	defer unlock()
	s := LoadState(path)
	fn(s)
	if err := SaveState(path, s); err != nil {
		return nil, err
	}
	return s, nil
}
