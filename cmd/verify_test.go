package cmd_test

import (
	"path/filepath"
	"testing"

	"github.com/brandonyoungdev/tldx/cmd"
	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/registrar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerify_NeedsCredentials(t *testing.T) {
	t.Setenv("TLDX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	t.Setenv(registrar.TokenEnv, "")
	t.Setenv(registrar.AccountEnv, "")

	c := cmd.NewRootCmd(config.NewTldxContext())
	c.SetArgs([]string{"example.com", "--verify"})
	assert.ErrorContains(t, c.Execute(), "tldx login cloudflare")
}

func TestVerify_AcceptsCredentials(t *testing.T) {
	t.Setenv("TLDX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	t.Setenv(registrar.TokenEnv, "token")
	t.Setenv(registrar.AccountEnv, "account")

	c := cmd.NewRootCmd(config.NewTldxContext())
	// Nobody can register under .google, so nothing is looked up.
	c.SetArgs([]string{"example.google", "--verify"})
	require.NoError(t, c.Execute())
}
