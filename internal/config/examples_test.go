package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestExampleConfigs loads each of the four shipped example configs and asserts
// that LoadFromFile returns no error. This catches YAML parse failures and
// validation rejections whenever the example files or the schema change.
//
// The test sets EVM_HIVE_MASTER_KEY so that MasterKey() calls inside any
// post-load code do not fail (LoadFromFile itself does not call MasterKey).
func TestExampleConfigs(t *testing.T) {
	// Locate the repo root relative to this test file.
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	// thisFile = .../internal/config/examples_test.go
	// repoRoot  = ../../../
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")

	t.Setenv("EVM_HIVE_MASTER_KEY", "0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")

	examples := []string{
		"example-eth.yml",
		"example-erc20.yml",
		"example-rawcall.yml",
		"example-deploy.yml",
	}

	for _, name := range examples {
		name := name // capture range variable
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(repoRoot, "configs", name)
			if _, err := os.Stat(path); os.IsNotExist(err) {
				t.Fatalf("example config not found: %s", path)
			}
			cfg, err := LoadFromFile(path)
			if err != nil {
				t.Fatalf("LoadFromFile(%q) returned error: %v", name, err)
			}
			// Basic sanity: RPC URL must be non-empty after loading.
			if cfg.RPC.URL == "" {
				t.Errorf("rpc.url is empty after loading %q", name)
			}
		})
	}
}
