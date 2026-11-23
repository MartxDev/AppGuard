package config

import (
	"encoding/json"
	"errors"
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
	BlockedLaunches  int       `json:"blockedLaunches"`
	PendingReboot    []string  `json:"pendingReboot,omitempty"`
	LastEvidence     []string  `json:"lastEvidence,omitempty"`
	LastError        string    `json:"lastError,omitempty"`
	LastEnforceNotes []string  `json:"lastEnforceNotes,omitempty"`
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
