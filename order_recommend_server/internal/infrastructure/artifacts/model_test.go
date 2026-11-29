package artifacts

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := findEngineDir(t)

	model, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(model.rateP40); got < 8000 {
		t.Fatalf("rate thresholds: got %d, want >= 8000", got)
	}
	if got := len(model.idle); got < 24000 {
		t.Fatalf("idle rows: got %d, want >= 24000", got)
	}

	if got := model.RateThreshold("1", 1, 0); got == 0 {
		t.Fatal("threshold for zone 1 is zero")
	}
	if got := model.RateThreshold("other", 1, 0); got == 0 {
		t.Fatal("fallback threshold is zero")
	}
	if got := model.PickupSeconds(1000); got <= 0 {
		t.Fatalf("pickup seconds: got %f", got)
	}
}

// findEngineDir ищет data/processed/engine независимо от рабочего каталога.
func findEngineDir(t *testing.T) string {
	t.Helper()

	if dir := os.Getenv("DRIVEE_ENGINE_DIR"); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			t.Fatalf("resolve DRIVEE_ENGINE_DIR: %v", err)
		}
		return abs
	}

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}

	root := filepath.Dir(file)
	for {
		candidate := filepath.Join(root, "data", "processed", "engine")
		if _, err := os.Stat(filepath.Join(candidate, "rule_config.json")); err == nil {
			return candidate
		}
		parent := filepath.Dir(root)
		if parent == root {
			break
		}
		root = parent
	}

	t.Skip("data/processed/engine not found; set DRIVEE_ENGINE_DIR")
	return ""
}
