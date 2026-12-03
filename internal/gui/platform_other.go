//go:build !windows

package gui

import (
	"errors"

	"gioui.org/io/event"
)

func viewHandle(event.Event) (uintptr, bool) { return 0, false }

func styleWindow(uintptr) {}

// FocusExisting no hace nada fuera de Windows.
func FocusExisting() bool { return false }

func openURL(url string) error { return errors.New("no disponible en este sistema: " + url) }

var errCancelled = errors.New("cancelado")

func fileDialog(uintptr, bool, string, string) (string, error) {
	return "", errors.New("los diálogos de archivo solo están disponibles en Windows")
}
