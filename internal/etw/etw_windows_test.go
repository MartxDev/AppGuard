//go:build windows

package etw

import (
	"os/exec"
	"testing"
	"time"

	"appguard/internal/winutil"
)

// TestProcessStart necesita permisos de administrador (la CI de GitHub los
// tiene); sin ellos se omite.
func TestProcessStart(t *testing.T) {
	if !winutil.IsElevated() {
		t.Skip("hace falta ejecutar como administrador")
	}
	got := make(chan ProcessStart, 1024)
	w, err := Start(func(ev ProcessStart) {
		select {
		case got <- ev:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	time.Sleep(300 * time.Millisecond) // la sesión tarda un poco en entregar
	cmd := exec.Command(winutil.System32("cmd.exe"), "/c", "exit")
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(cmd.Process.Pid)
	_ = cmd.Wait()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-got:
			if ev.PID == pid {
				t.Logf("aviso de ETW en %v (padre %d)", time.Since(start), ev.ParentPID)
				if err := w.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				w2, err := Start(func(ProcessStart) {})
				if err != nil {
					t.Fatalf("no se pudo volver a abrir la sesión: %v", err)
				}
				w2.Close()
				return
			}
		case <-deadline:
			t.Fatalf("ETW no avisó del proceso %d (%d eventos recibidos)", pid, w.Events())
		}
	}
}

func TestOnlyOneWatcher(t *testing.T) {
	if !winutil.IsElevated() {
		t.Skip("hace falta ejecutar como administrador")
	}
	w, err := Start(func(ProcessStart) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := Start(func(ProcessStart) {}); err == nil {
		t.Fatal("no debería permitir dos sesiones a la vez")
	}
}
