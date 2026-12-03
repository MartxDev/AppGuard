package update

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Status es update.json: lo que saben el servicio y la interfaz de las
// actualizaciones. Lo escriben el servicio y la interfaz (elevada).
type Status struct {
	Checked   time.Time `json:"checked,omitempty"`
	Latest    string    `json:"latest,omitempty"` // última versión publicada (sin "v")
	Available bool      `json:"available"`
	Notes     string    `json:"notes,omitempty"`
	URL       string    `json:"url,omitempty"`
	Published time.Time `json:"published,omitempty"`
	Error     string    `json:"error,omitempty"`

	// Pending es la versión que se está instalando (para avisar al terminar
	// o detectar que falló); Failed, la última que no se pudo instalar sola.
	Pending   string    `json:"pending,omitempty"`
	PendingAt time.Time `json:"pendingAt,omitempty"`
	Failed    string    `json:"failed,omitempty"`
	// Notified es la última versión de la que se avisó (una vez por versión).
	Notified string `json:"notified,omitempty"`
}

// LoadStatus lee el estado; si no existe o está dañado, devuelve uno vacío.
func LoadStatus(path string) Status {
	var s Status
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// SaveStatus escribe el estado de forma atómica.
func SaveStatus(path string, s Status) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Check consulta GitHub, actualiza el estado en path y lo devuelve junto con
// la versión publicada (nil si no hay ninguna).
func (c *Client) Check(ctx context.Context, path string) (Status, *Release, error) {
	st := LoadStatus(path)
	st.Checked = time.Now()
	rel, err := c.Latest(ctx)
	if err != nil {
		st.Error = err.Error()
		if errors.Is(err, ErrNoRelease) {
			st.Available, st.Latest = false, ""
		}
		_ = SaveStatus(path, st)
		return st, nil, err
	}
	st.Error = ""
	st.Latest = rel.Version()
	st.Available = Newer(rel.Tag, Current())
	st.Notes, st.URL, st.Published = rel.Notes, rel.URL, rel.Published
	_ = SaveStatus(path, st)
	return st, rel, nil
}
