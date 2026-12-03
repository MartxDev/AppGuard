// Package tui es la interfaz de terminal de AppGuard (bubbletea). Habla con
// el sistema a través de core.Backend, que tiene una implementación real para
// Windows y otra de demostración para probar la navegación en cualquier SO.
package tui

import "appguard/internal/core"

// Alias de los tipos compartidos con la interfaz gráfica.
type (
	Backend     = core.Backend
	Proposal    = core.Proposal
	ApplyResult = core.ApplyResult
)

// NewDemo crea el backend de demostración.
func NewDemo() Backend { return core.NewDemo() }
