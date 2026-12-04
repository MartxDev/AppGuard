package space

import "appguard/internal/inventory"

// fmtBytes es un tamaño legible («1,2 GB»).
func fmtBytes(n int64) string { return inventory.HumanSize(n) }

// FormatBytes es un tamaño legible («1,2 GB»).
func FormatBytes(n int64) string { return fmtBytes(n) }
