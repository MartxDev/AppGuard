//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "fakeintrusive solo funciona en Windows (es una app de prueba para AppGuard).")
	os.Exit(2)
}
