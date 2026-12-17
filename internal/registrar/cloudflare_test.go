package registrar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brandonyoungdev/tldx/internal/resolver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestCloudflareFromEnv(t *testing.T) {
	t.Setenv(TokenEnv, "t")
	t.Setenv(AccountEnv, "")
	_, err := CloudflareFromEnv()
	assert.ErrorContains(t, err, AccountEnv)

	t.Setenv(AccountEnv, "a")
	c, err := CloudflareFromEnv()
	require.NoError(t, err)
	assert.Equal(t, 20, c.BatchSize())
}

func TestCloudflare_BadAddress(t *testing.T) {
	c := &Cloudflare{base: "://bad", http: http.DefaultClient}
	_, err := c.Check(context.Background(), []string{"a.com"})
	assert.Error(t, err)
	assert.Equal(t, "Cloudflare", c.Name())
	assert.Equal(t, cloudflareBatch, c.BatchSize())
}
