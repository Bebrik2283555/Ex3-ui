//go:build linux

package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDashboardCPUUsesItsOwnLatestCounterInterval(t *testing.T) {
	proc := t.TempDir()
	t.Setenv("HOST_PROC", proc)
	writeStat := func(line string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(proc, "stat"), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(svc *ServerService, want float64, wantAvailable bool) {
		t.Helper()
		got, available, err := svc.sampleCPUUtilization()
		if err != nil || got != want || available != wantAvailable {
			t.Fatalf("CPU = %v, available=%t, err=%v; want %v, available=%t", got, available, err, want, wantAvailable)
		}
	}
	var dashboard, reporter ServerService
	writeStat("cpu 100 0 0 100 0 0 0 0 0 0")
	check(&dashboard, 0, false)
	writeStat("cpu 200 0 0 100 0 0 0 0 0 0")
	check(&reporter, 0, false)
	writeStat("cpu 200 0 0 150 50 0 0 0 0 0")
	check(&dashboard, 50, true)
	writeStat("cpu 200 0 0 250 50 0 0 0 0 0")
	check(&dashboard, 0, true)
	writeStat("cpu 10 0 0 20 0 0 0 0 0 0")
	check(&dashboard, 0, false)
	writeStat("cpu 110 0 0 20 0 0 0 0 0 0")
	check(&dashboard, 100, true)
}
