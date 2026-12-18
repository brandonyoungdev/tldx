package cmd_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/brandonyoungdev/tldx/cmd"
	"github.com/brandonyoungdev/tldx/internal/registrar"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeCloudflare answers for the token "good", which can use the given accounts.
func fakeCloudflare(t *testing.T, accounts string) {
	t.Helper()
	http.DefaultClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "api.cloudflare.com", r.URL.Host)
		code, body := http.StatusOK, `{"success":true,"result":`+accounts+`}`
		switch {
		case r.Header.Get("Authorization") != "Bearer good":
			code, body = http.StatusForbidden, `{"success":false,"errors":[{"message":"Authentication error"}]}`
		case strings.HasSuffix(r.URL.Path, "/domain-check"):
			body = `{"success":true,"result":{"domains":[{"name":"example.com","registrable":false}]}}`
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultClient.Transport = nil })
}

func run(t *testing.T, c *cobra.Command, input string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetIn(strings.NewReader(input))
	c.SetArgs(args)
	err := c.Execute()
	return out.String(), err
}

func TestLogin(t *testing.T) {
	t.Setenv(registrar.TokenEnv, "")
	fakeCloudflare(t, `[{"id":"acc1","name":"Mine"}]`)
	t.Cleanup(func() { _, _ = registrar.DeleteLogin() })

	out, err := run(t, cmd.NewLoginCmd(), "good\n", "cloudflare")
	require.NoError(t, err)
	assert.Contains(t, out, "Logged in to Cloudflare for Mine.")
	l, ok, err := registrar.LoadLogin()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, registrar.Login{Token: "good", Account: "acc1"}, l)

	_, err = registrar.LoadCloudflare()
	assert.NoError(t, err, "--verify uses the saved login")

	out, err = run(t, cmd.NewLogoutCmd(), "", "cloudflare")
	require.NoError(t, err)
	assert.Contains(t, out, "Logged out of Cloudflare.")
	out, err = run(t, cmd.NewLogoutCmd(), "")
	require.NoError(t, err)
	assert.Contains(t, out, "Not logged in")
}

func TestLogin_ChoosesAnAccount(t *testing.T) {
	fakeCloudflare(t, `[{"id":"acc1","name":"One"},{"id":"acc2","name":"Two"}]`)
	t.Cleanup(func() { _, _ = registrar.DeleteLogin() })

	out, err := run(t, cmd.NewLoginCmd(), "good\n2\n")
	require.NoError(t, err)
	assert.Contains(t, out, "2. Two (acc2)")
	l, _, _ := registrar.LoadLogin()
	assert.Equal(t, "acc2", l.Account)

	_, err = run(t, cmd.NewLoginCmd(), "good\n3\n")
	assert.ErrorContains(t, err, "from 1 to 2")

	_, err = run(t, cmd.NewLoginCmd(), "good\n", "--account", "acc9")
	require.NoError(t, err)
	l, _, _ = registrar.LoadLogin()
	assert.Equal(t, "acc9", l.Account)
}

func TestLogin_Refused(t *testing.T) {
	fakeCloudflare(t, `[]`)
	for name, tc := range map[string]struct{ input, want string }{
		"no token":   {"", "no token given"},
		"bad token":  {"bad\nacc1\n", "cannot check names with Cloudflare Registrar: Cloudflare answered 403 Forbidden: Authentication error"},
		"no account": {"good\n", "no account ID given"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := run(t, cmd.NewLoginCmd(), tc.input)
			assert.ErrorContains(t, err, tc.want)
		})
	}
	_, err := run(t, cmd.NewLoginCmd(), "bad\n", "--account", "acc1")
	assert.ErrorContains(t, err, "cannot check names")

	_, err = run(t, cmd.NewLoginCmd(), "good\n", "godaddy")
	assert.Error(t, err)
	_, ok, _ := registrar.LoadLogin()
	assert.False(t, ok)
}

func TestLogout_MentionsTheEnvironment(t *testing.T) {
	t.Setenv(registrar.TokenEnv, "x")
	out, err := run(t, cmd.NewLogoutCmd(), "")
	require.NoError(t, err)
	assert.Contains(t, out, "still set")
}

func TestLogin_AsksForTheAccount(t *testing.T) {
	fakeCloudflare(t, `[]`)
	t.Cleanup(func() { _, _ = registrar.DeleteLogin() })

	out, err := run(t, cmd.NewLoginCmd(), "good\nacc7\n")
	require.NoError(t, err)
	assert.Contains(t, out, "Account ID")
	assert.Contains(t, out, "Logged in to Cloudflare for acc7.")
	l, _, _ := registrar.LoadLogin()
	assert.Equal(t, "acc7", l.Account)
}

func TestLogin_InputFails(t *testing.T) {
	fakeCloudflare(t, `[{"id":"acc1","name":"One"},{"id":"acc2","name":"Two"}]`)
	broken := errors.New("stdin closed")
	for name, in := range map[string]io.Reader{
		"token":   iotest.ErrReader(broken),
		"account": io.MultiReader(strings.NewReader("good\n"), iotest.ErrReader(broken)),
	} {
		c := cmd.NewLoginCmd()
		c.SetOut(io.Discard)
		c.SetErr(io.Discard)
		c.SetIn(in)
		c.SetArgs(nil)
		assert.ErrorIs(t, c.Execute(), broken, name)
	}
}

func TestLogin_PasswordStoreFails(t *testing.T) {
	t.Setenv(registrar.TokenEnv, "")
	fakeCloudflare(t, `[{"id":"acc1","name":"One"}]`)
	keyring.MockInitWithError(errors.New("locked"))
	t.Cleanup(keyring.MockInit)

	_, err := run(t, cmd.NewLoginCmd(), "good\n")
	assert.ErrorContains(t, err, "locked")
	_, err = run(t, cmd.NewLogoutCmd(), "")
	assert.ErrorContains(t, err, "remove the saved token")
}
