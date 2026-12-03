//go:build !windows

package main

import (
	"fmt"
	"os"
)

// AppGuard solo funciona en Windows: fuera de él el comando solo explica eso
// (los paquetes con lógica pura se siguen compilando y probando).
func run(cmd string, args []string) int {
	fmt.Fprintln(os.Stderr, "AppGuard solo funciona en Windows.")
	return 2
}

func attachConsole() {}
