package cmd_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tldx-cmd-test")
	if err != nil {
		panic(err)
	}
	cache := filepath.Join(dir, "rdap.json")
	if err := os.WriteFile(cache, []byte("{}"), 0o600); err != nil {
		panic(err)
	}
	os.Setenv("TLDX_CACHE", cache)
	os.Setenv("TLDX_CONFIG", filepath.Join(dir, "config.toml"))

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
