package mcpserver

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/resolver"
	"github.com/openrdap/rdap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func isolatedService(t *testing.T) *Service {
	t.Helper()
	t.Setenv("TLDX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	return NewService()
}

// specsFor builds count specs spread over the given keywords and TLDs, so the
// dimensions overBudgetMessage reads back are exactly as stated.
func specsFor(count, keywords, tlds int) []resolver.DomainSpec {
	specs := make([]resolver.DomainSpec, 0, count)
	for i := range count {
		specs = append(specs, resolver.DomainSpec{
			Domain:  fmt.Sprintf("d%d.example", i),
			Keyword: fmt.Sprintf("keyword%d", i%keywords),
			TLD:     fmt.Sprintf("tld%d", i%tlds),
		})
	}
	return specs
}

func TestOverBudgetMessage_BlamesPrefixesAndSuffixes(t *testing.T) {
	msg := overBudgetMessage(specsFor(1200, 1, 1), "")

	assert.Contains(t, msg, "1200 domains exceeds")
	assert.Contains(t, msg, "prefixes and suffixes multiply")
	assert.NotContains(t, msg, "tld_preset", "no preset was used")
}

func TestOverBudgetMessage_FallsBackWhenNoDimensionDominates(t *testing.T) {
	msg := overBudgetMessage(specsFor(1, 1, 1), "")

	assert.Contains(t, msg, "Every dimension is already small")
	assert.Contains(t, msg, "limit=", "the escape hatch is always offered")
}

func TestCollect_ReportsAnEarlyStopWithoutALimit(t *testing.T) {
	s := isolatedService(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	resp := s.collect(ctx, s.context(), specsFor(3, 1, 1), 0)

	require.True(t, resp.Truncated)
	assert.Zero(t, resp.Checked)
	assert.Contains(t, resp.Note, "Stopped early after 0 of 3 domains")
	assert.Equal(t, []string{"d0.example", "d1.example", "d2.example"}, resp.Unchecked)
}

type slowRDAP struct{}

func (slowRDAP) Do(req *rdap.Request) (*rdap.Response, error) {
	if strings.HasPrefix(req.Query, "slow") {
		select {
		case <-time.After(time.Minute):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	return &rdap.Response{Object: &rdap.Domain{}}, nil
}

func TestCollect_ListsWhatTheDeadlineCutOff(t *testing.T) {
	t.Setenv("TLDX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	synctest.Test(t, func(t *testing.T) {
		s := NewService(WithResolverFactory(
			func(app *config.TldxContext, opts ...resolver.ResolverOption) *resolver.ResolverService {
				return resolver.NewResolverService(app, append(opts, resolver.WithRDAPQuerier(slowRDAP{}))...)
			}))
		app := s.context()
		app.Config.ContextTimeout = 2 * time.Minute

		specs := []resolver.DomainSpec{{Domain: "fast.com"}, {Domain: "slow1.com"}, {Domain: "slow2.com"}}
		resp := s.collect(context.Background(), app, specs, 0)

		require.True(t, resp.Truncated)
		assert.Equal(t, 1, resp.Checked)
		assert.Equal(t, []string{"slow1.com", "slow2.com"}, resp.Unchecked)
		assert.Contains(t, resp.Note, "Send the domains in unchecked in another call")

		many := make([]resolver.DomainSpec, MaxDomainsPerCall+5)
		for i := range many {
			many[i] = resolver.DomainSpec{Domain: fmt.Sprintf("slow%d.com", i)}
		}
		resp = s.collect(context.Background(), app, many, 1)
		require.True(t, resp.Truncated)
		assert.Len(t, resp.Unchecked, MaxDomainsPerCall, "the list is capped")
	})
}

type perDomainRDAP struct {
	available map[string]bool
}

func (m *perDomainRDAP) Do(req *rdap.Request) (*rdap.Response, error) {
	if m.available[req.Query] {
		return nil, &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."}
	}
	return &rdap.Response{Object: &rdap.Domain{}}, nil
}

func TestCollect_OnlyForSaleLimitCountsForSaleHits(t *testing.T) {
	t.Setenv("TLDX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	mock := &perDomainRDAP{available: map[string]bool{"avail1.com": true, "avail2.com": true}}
	txt := func(_ context.Context, name string) ([]string, error) {
		if strings.Contains(name, "avail") {
			return nil, nil
		}
		return []string{"v=FORSALE1;fval=USD100"}, nil
	}
	s := NewService(WithResolverFactory(
		func(app *config.TldxContext, opts ...resolver.ResolverOption) *resolver.ResolverService {
			opts = append(opts, resolver.WithRDAPQuerier(mock), resolver.WithTXTLookup(txt))
			return resolver.NewResolverService(app, opts...)
		}))

	app := s.context()
	app.Config.MaxRetries = 0
	app.Config.ConcurrencyLimit = 1
	app.Config.DNSConcurrency = 1
	app.Config.CheckForSale = true
	app.Config.OnlyForSale = true

	specs := []resolver.DomainSpec{
		{Domain: "avail1.com"}, {Domain: "avail2.com"},
		{Domain: "sale1.com"}, {Domain: "sale2.com"}, {Domain: "sale3.com"},
	}
	resp := s.collect(context.Background(), app, specs, 2)

	var domains []string
	for _, r := range resp.Results {
		domains = append(domains, r.Domain)
	}
	assert.Equal(t, []string{"sale1.com", "sale2.com"}, domains)
	require.True(t, resp.Truncated)
	assert.Contains(t, resp.Note, "reached limit of 2 for-sale domain(s)")
	assert.Empty(t, resp.Unchecked, "the limit was the point")
}

func TestLimitNoun(t *testing.T) {
	cases := []struct {
		onlyAvailable bool
		onlyForSale   bool
		want          string
	}{
		{false, false, "available"},
		{true, false, "available"},
		{false, true, "for-sale"},
		{true, true, "available or for-sale"},
	}

	for _, tc := range cases {
		cfg := &config.TldxConfigOptions{OnlyAvailable: tc.onlyAvailable, OnlyForSale: tc.onlyForSale}
		assert.Equal(t, tc.want, limitNoun(cfg))
	}
}
