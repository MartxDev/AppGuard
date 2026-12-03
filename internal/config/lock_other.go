//go:build !windows

package config

import (
	"sync"
	"time"
)

var lockMu sync.Mutex

// lockFile fuera de Windows solo protege dentro del proceso (pruebas).
func lockFile(string, time.Duration) (func(), error) {
	lockMu.Lock()
	return lockMu.Unlock, nil
}
