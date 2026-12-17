package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brandonyoungdev/tldx/cmd"
	"github.com/brandonyoungdev/tldx/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runStatus(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	c := cmd.NewStatusCmd()
	c.SetOut(&out)
	c.SetArgs(args)
	require.NoError(t, c.Execute())
	return out.String()
}

func TestStatus(t *testing.T) {
	t.Setenv("TLDX_CACHE", filepath.Join(t.TempDir(), "rdap.json"))
	assert.Contains(t, runStatus(t), "No registry is known to be refusing")

	table := registry.Default()
	cooldowns := registry.LoadCooldowns()
	for tld, b := range map[string]registry.Block{
		"digital": {Until: time.Now().Add(23*time.Hour + 30*time.Minute), Stated: true},
		"design":  {Until: time.Now().Add(15 * time.Minute)},
	} {
		backend := table.Backend(table.Lookup("x." + tld).RDAP)
		cooldowns.Save(registry.CooldownKey("rdap", backend), b)
	}

	out := runStatus(t)
	assert.Regexp(t, `(?s)GoDaddy Registry: refusing RDAP lookups\n  until .* \(in 15m, estimated\).*Identity Digital`, out)
	assert.Regexp(t, `Identity Digital: refusing RDAP lookups\n  until .* \(in 23h 30m\)\n  451 TLD\(s\): \.ai `, out)

	assert.Contains(t, runStatus(t, "--clear"), "Forgot all blocks")
	assert.Contains(t, runStatus(t), "No registry is known")
}

func TestStatus_ClearFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TLDX_CACHE", filepath.Join(dir, "rdap.json"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "cooldowns.json", "sub"), 0o700))

	c := cmd.NewStatusCmd()
	c.SetArgs([]string{"--clear"})
	assert.ErrorContains(t, c.Execute(), "clear remembered blocks")
}
