//go:build !windows

package gui

import "gioui.org/io/event"

func viewHandle(event.Event) (uintptr, bool) { return 0, false }

func styleWindow(uintptr) {}

// FocusExisting no hace nada fuera de Windows.
func FocusExisting() bool { return false }
