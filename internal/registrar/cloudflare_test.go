package registrar

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandonyoungdev/tldx/internal/resolver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func serve(t *testing.T, code int, reply string) *Cloudflare {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/accounts/acc/registrar/domain-check", r.URL.Path)
		assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		var body struct{ Domains []string }
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.NotEmpty(t, body.Domains)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return &Cloudflare{base: srv.URL, account: "acc", token: "secret", http: srv.Client()}
}

func TestCloudflare_Offers(t *testing.T) {
	c := serve(t, 200, `{"success":true,"errors":[],"messages":[],"result":{"domains":[
		{"name":"free.com","registrable":true,"tier":"standard","pricing":{"currency":"USD","registration_cost":"8.57","renewal_cost":"9.57"}},
		{"name":"coffee.xyz","registrable":false,"reason":"domain_premium","tier":"premium"},
		{"name":"example.com","registrable":false,"reason":"domain_unavailable"},
		{"name":"example.py","registrable":false,"reason":"extension_disallows_registration"},
		{"name":"mybrand.uk","registrable":false,"reason":"extension_not_supported_via_api"},
		{"name":"example.horse","registrable":false,"reason":"extension_not_supported"}
	]}}`)
	offers, err := c.Check(context.Background(), []string{"free.com"})
	require.NoError(t, err)

	kinds := map[string]resolver.OfferKind{}
	for name, o := range offers {
		kinds[name] = o.Kind
	}
	assert.Equal(t, map[string]resolver.OfferKind{
		"free.com": resolver.OfferStandard, "coffee.xyz": resolver.OfferPremium,
		"example.com": resolver.OfferRefused, "example.py": resolver.OfferRefused,
		"mybrand.uk": resolver.OfferUnsupported, "example.horse": resolver.OfferUnsupported,
	}, kinds)
	assert.Equal(t, &resolver.Price{Currency: "USD", Registration: "8.57", Renewal: "9.57"}, offers["free.com"].Price)
	assert.Equal(t, "https://www.cloudflare.com/domains/search?q=free.com", offers["free.com"].URL)
	assert.Equal(t, "https://www.cloudflare.com/domains/search?q=coffee.xyz", offers["coffee.xyz"].URL)
	assert.Empty(t, offers["example.com"].URL)
}

func TestCloudflare_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		code        int
		reply, want string
	}{
		"bad token": {403, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`, "403 Forbidden: Authentication error"},
		"not JSON":  {502, `<html>`, "502 Bad Gateway"},
		"failure":   {200, `{"success":false,"errors":[{"code":1,"message":"nope"}]}`, "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := serve(t, tc.code, tc.reply).Check(context.Background(), []string{"a.com"})
			assert.ErrorContains(t, err, tc.want)
		})
	}

	t.Run("a network error hides the account", func(t *testing.T) {
		c := &Cloudflare{base: "http://127.0.0.1:1", account: "my-account", token: "secret", http: http.DefaultClient}
		_, err := c.Check(context.Background(), []string{"a.com"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "my-account")
	})
}

func TestMain(m *testing.M) {
	keyring.MockInit()
	os.Exit(m.Run())
}

func TestLoadCloudflare(t *testing.T) {
	t.Setenv(TokenEnv, "")
	t.Setenv(AccountEnv, "")
	_, err := LoadCloudflare()
	assert.ErrorContains(t, err, "tldx login cloudflare")

	require.NoError(t, SaveLogin(Login{Token: "saved", Account: "acc"}))
	t.Cleanup(func() { _, _ = DeleteLogin() })
	c, err := LoadCloudflare()
	require.NoError(t, err)
	assert.Equal(t, "saved", c.token)

	t.Setenv(TokenEnv, "env")
	_, err = LoadCloudflare()
	assert.ErrorContains(t, err, AccountEnv)

	t.Setenv(AccountEnv, "a")
	c, err = LoadCloudflare()
	require.NoError(t, err)
	assert.Equal(t, "env", c.token, "the environment comes first")
	assert.Equal(t, 20, c.BatchSize())
}

func TestLogin(t *testing.T) {
	removed, err := DeleteLogin()
	require.NoError(t, err)
	assert.False(t, removed)

	require.NoError(t, SaveLogin(Login{Token: "t", Account: "a"}))
	l, ok, err := LoadLogin()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, Login{Token: "t", Account: "a"}, l)

	removed, err = DeleteLogin()
	require.NoError(t, err)
	assert.True(t, removed)
	_, ok, err = LoadLogin()
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, keyring.Set(keyringService, keyringUser, "not json"))
	_, _, err = LoadLogin()
	assert.ErrorContains(t, err, "cannot be read")
	_, _ = DeleteLogin()
}

func TestLogin_NoPasswordStore(t *testing.T) {
	keyring.MockInitWithError(errors.New("no store"))
	t.Cleanup(keyring.MockInit)
	t.Setenv(TokenEnv, "")

	assert.ErrorContains(t, SaveLogin(Login{Token: "t", Account: "a"}), TokenEnv)
	_, err := LoadCloudflare()
	assert.ErrorContains(t, err, "no store")
	_, err = DeleteLogin()
	assert.Error(t, err)
}

func TestAccounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/accounts", r.URL.Path)
		assert.Empty(t, r.Header.Get("Content-Type"))
		_, _ = w.Write([]byte(`{"success":true,"errors":[],"result":[{"id":"1","name":"One"},{"id":"2","name":"Two"}]}`))
	}))
	defer srv.Close()
	c := &Cloudflare{base: srv.URL, token: "t", http: srv.Client()}
	accounts, err := c.Accounts(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []Account{{"1", "One"}, {"2", "Two"}}, accounts)
}

func TestCloudflare_UnexpectedResult(t *testing.T) {
	_, err := serve(t, 200, `{"success":true,"result":"text"}`).Check(context.Background(), []string{"a.com"})
	assert.ErrorContains(t, err, "unexpected reply")
}

func TestCloudflare_BadAddress(t *testing.T) {
	c := &Cloudflare{base: "://bad", http: http.DefaultClient}
	_, err := c.Check(context.Background(), []string{"a.com"})
	assert.Error(t, err)
	assert.Equal(t, "Cloudflare", c.Name())
	assert.Equal(t, cloudflareBatch, c.BatchSize())
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const oneFreeName = `{"success":true,"result":{"domains":[{"name":"a.com","registrable":true}]}}`

func TestCloudflare_RateLimit(t *testing.T) {
	type answer struct {
		code    int
		body    string
		headers []string
	}
	reply := func(code int, body string, headers ...string) answer { return answer{code, body, headers} }
	fake := func(replies ...answer) (*Cloudflare, *[]time.Time) {
		var at []time.Time
		return &Cloudflare{base: "https://api", account: "acc", http: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			at = append(at, time.Now())
			a := replies[0]
			if len(replies) > 1 {
				replies = replies[1:]
			}
			h := http.Header{}
			for i := 0; i < len(a.headers); i += 2 {
				h.Set(a.headers[i], a.headers[i+1])
			}
			return &http.Response{StatusCode: a.code, Header: h, Body: io.NopCloser(strings.NewReader(a.body))}, nil
		})}}, &at
	}

	t.Run("waits for the window when no requests are left", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, at := fake(reply(200, oneFreeName, "Ratelimit", `"registrar_domain_check";r=0;t=40`))
			for range 2 {
				_, err := c.Check(context.Background(), []string{"a.com"})
				require.NoError(t, err)
			}
			assert.Equal(t, 40*time.Second, (*at)[1].Sub((*at)[0]))
		})
	})

	t.Run("retries after a 429", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, at := fake(reply(429, `{}`, "Retry-After", "7"), reply(200, oneFreeName))
			offers, err := c.Check(context.Background(), []string{"a.com"})
			require.NoError(t, err)
			assert.Equal(t, resolver.OfferStandard, offers["a.com"].Kind)
			assert.Equal(t, 7*time.Second, (*at)[1].Sub((*at)[0]))
		})
	})

	t.Run("gives up after a few tries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, at := fake(reply(429, `{}`, "Ratelimit", `"x";r=0;t=5`))
			_, err := c.Check(context.Background(), []string{"a.com"})
			assert.ErrorContains(t, err, "429 Too Many Requests")
			assert.Len(t, *at, maxLimitedTries)
			assert.Equal(t, 5*time.Second, (*at)[1].Sub((*at)[0]))
		})
	})

	t.Run("a 429 without a time waits a default", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, at := fake(reply(429, ``), reply(200, oneFreeName))
			_, err := c.Check(context.Background(), []string{"a.com"})
			require.NoError(t, err)
			assert.Equal(t, defaultLimitWait, (*at)[1].Sub((*at)[0]))
		})
	})

	t.Run("stops waiting when cancelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, _ := fake(reply(429, `{}`, "Retry-After", "60"))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := c.Check(ctx, []string{"a.com"})
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		})
	})
}

func TestRateLimit_UnreadableHeader(t *testing.T) {
	c := NewCloudflare("token", "account")
	c.rateLimit(&http.Response{StatusCode: http.StatusOK, Header: http.Header{"Ratelimit": {`"check";r=0;t=soon`}}})
	assert.False(t, c.waitUntil.After(time.Now()), "an unreadable reset time means no wait")
}

func TestCall_UnsendableBody(t *testing.T) {
	err := NewCloudflare("token", "account").call(context.Background(), http.MethodPost, "/x", make(chan int), nil)
	assert.ErrorContains(t, err, "unsupported type")
}
