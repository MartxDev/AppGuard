//go:build !windows

package gui

import (
	"image"

	"appguard/internal/config"
)

func extractTargetIcon(config.Target, int) image.Image { return nil }
