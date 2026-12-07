package fhirpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Plan 007, criterio 7: scripts/cost.sh falla cerrado. Se prueba con binarios de
// prueba falsos (COST_BIN): uno que sale con error, uno que no imprime COST y uno
// que sí. Usa /usr/bin/time -l, que es el de macOS.
func TestCostScriptFailsClosed(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("scripts/cost.sh uses the macOS /usr/bin/time -l")
	}
	dir := t.TempDir()
	fake := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(bin string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "sh", filepath.Join("scripts", "cost.sh"), "2", "x")
		cmd.Env = append(os.Environ(), "COST_BIN="+bin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// El binario sale con error, aunque haya imprimido una línea COST.
	if out, err := run(fake("fails", "echo 'COST x open_ms=1 newcontext_ms=1 heap_kb=1'; echo 'FAIL'; exit 1")); err == nil || !strings.Contains(out, "failed") {
		t.Errorf("a failing test binary: err %v, output %q", err, out)
	}
	// Sale bien, pero sin línea COST (el test se omitió).
	if out, err := run(fake("skips", "echo 'ok'; exit 0")); err == nil || !strings.Contains(out, "no COST line") {
		t.Errorf("a binary without a COST line: err %v, output %q", err, out)
	}
	// Sale bien y la imprime: dos rondas, dos líneas con el RSS.
	out, err := run(fake("works", "echo 'COST x open_ms=1 newcontext_ms=2 heap_kb=3'; exit 0"))
	if err != nil || strings.Count(out, "COST x open_ms=1 newcontext_ms=2 heap_kb=3 rss_kb=") != 2 {
		t.Errorf("a working binary: err %v, output %q", err, out)
	}
}
