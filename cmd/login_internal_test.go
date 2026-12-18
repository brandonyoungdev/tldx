package cmd

import (
	"bufio"
	"bytes"
	"os"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/term"
)

func TestReadToken_Terminal(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { r.Close(); w.Close() })
	isTerminal = func(int) bool { return true }
	readPassword = func(int) ([]byte, error) { return []byte(" secret \n"), nil }
	t.Cleanup(func() { isTerminal, readPassword = term.IsTerminal, term.ReadPassword })

	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetIn(r)
	token, err := readToken(c, bufio.NewReader(r))
	require.NoError(t, err)
	assert.Equal(t, "secret", token)
	assert.Equal(t, "Token: \n", out.String(), "the token is not echoed")
}
