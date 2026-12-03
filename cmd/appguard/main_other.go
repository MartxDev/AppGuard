//go:build !windows

package main

import (
	"fmt"
	"os"

	"appguard/internal/tui"
)

// En sistemas que no son Windows solo está disponible la demostración de la
// interfaz (útil para desarrollar y revisar la navegación).
func run(cmd string, args []string) int {
	if cmd == "ui" && hasFlag(args, "--demo") {
		if err := tui.Run(tui.NewDemo()); err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "AppGuard solo funciona en Windows. Fuera de Windows puedes probar la interfaz con: appguard ui --demo")
	return 2
}

func attachConsole() {}
