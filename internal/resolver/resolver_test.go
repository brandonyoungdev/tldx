package resolver

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/registry"
	"github.com/openrdap/rdap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rdapFunc func(*rdap.Request) (*rdap.Response, error)

func (f rdapFunc) Do(r *rdap.Request) (*rdap.Response, error) { return f(r) }

var (
	errNXDOMAIN  = &net.DNSError{Err: "no such host", IsNotFound: true}
	rdapNotFound = rdapFunc(func(*rdap.Request) (*rdap.Response, error) {
		return nil, &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."}
	})
	rdapFound = rdapFunc(func(*rdap.Request) (*rdap.Response, error) {
		return &rdap.Response{Object: &rdap.Domain{}}, nil
	})
)

func rdapError(text string) rdapFunc {
	return func(*rdap.Request) (*rdap.Response, error) { return nil, errors.New(text) }
}

func noDNS(context.Context, string) ([]string, error) { return nil, errNXDOMAIN }

func onlyRegistered(name string) lookupFunc {
	return func(_ context.Context, q string) ([]string, error) {
		if q == name+"." {
			return []string{"ns1.example.net."}, nil
		}
		return nil, errNXDOMAIN
	}
}

func whoisReply(text string, err error) ResolverOption {
	return WithWhoisFetcher(func(string, ...string) (string, error) { return text, err })
}

func fastRetries() *config.TldxContext {
	app := config.NewTldxContext()
	app.Config.InitialBackoff = time.Millisecond
	return app
}

func TestCheckDomain(t *testing.T) {
	cases := []struct {
		name   string
		domain string
		opts   []ResolverOption
		status Status
		source Source
		err    string
	}{
		{
			name: "NS records prove it is taken without asking the registry", domain: "x.com",
			opts:   []ResolverOption{WithNSLookup(onlyRegistered("x.com")), WithRDAPQuerier(rdapError("must not be asked"))},
			status: StatusTaken, source: SourceDNS,
		},
		{
			name: "no DNS is not proof that it is free", domain: "x.com",
			opts:   []ResolverOption{WithNSLookup(noDNS), WithRDAPQuerier(rdapFound)},
			status: StatusTaken, source: SourceRDAP,
		},
		{
			name: "RDAP 404", domain: "x.com",
			opts:   []ResolverOption{WithNSLookup(noDNS), WithRDAPQuerier(rdapNotFound)},
			status: StatusAvailable, source: SourceRDAP,
		},
		{
			name: "a resolver that answers for everything is ignored", domain: "x.com",
			opts: []ResolverOption{
				WithNSLookup(func(context.Context, string) ([]string, error) { return []string{"ns1.hijack."}, nil }),
				WithRDAPQuerier(rdapNotFound),
			},
			status: StatusAvailable, source: SourceRDAP,
		},
		{
			name: "broken DNS falls through to the registry", domain: "x.com",
			opts: []ResolverOption{
				WithNSLookup(func(context.Context, string) ([]string, error) { return nil, errors.New("SERVFAIL") }),
				WithRDAPQuerier(rdapFound),
			},
			status: StatusTaken, source: SourceRDAP,
		},
		{
			name: "RDAP failure falls back to WHOIS", domain: "x.com",
			opts:   []ResolverOption{WithRDAPQuerier(rdapError("boom")), whoisReply("No match for x.com", nil)},
			status: StatusAvailable, source: SourceWHOIS,
		},
		{
			name: "a TLD without RDAP uses WHOIS", domain: "x.io",
			opts:   []ResolverOption{WithRDAPQuerier(rdapFound), whoisReply("Domain not found.", nil)},
			status: StatusAvailable, source: SourceWHOIS,
		},
		{
			name: "issue 145: every source failing is unknown, not available", domain: "x.com",
			opts:   []ResolverOption{WithNSLookup(noDNS), WithRDAPQuerier(rdapError("boom")), whoisReply("", errors.New("connection refused"))},
			status: StatusUnknown, err: "boom; WHOIS: connection refused",
		},
		{
			name: "issue 145: WHOIS alone failing is unknown, not available", domain: "x.io",
			opts:   []ResolverOption{WithNSLookup(noDNS), whoisReply("", errors.New("connection reset"))},
			status: StatusUnknown, err: "connection reset",
		},
		{
			name: "a cut-off WHOIS reply is not evidence", domain: "x.io",
			opts:   []ResolverOption{whoisReply("No match for x.io", errors.New("connection reset"))},
			status: StatusUnknown, err: "connection reset",
		},
		{
			name: "a network error mentioning 404 is not a 404", domain: "404ai.com",
			opts:   []ResolverOption{WithRDAPQuerier(rdapError(`Get "https://rdap.verisign.com/com/v1/domain/404ai.com": refused by policy`))},
			status: StatusUnknown, err: "refused by policy",
		},
		{
			name: "a TLD with no lookup service", domain: "x.gr",
			opts:   []ResolverOption{WithNSLookup(noDNS)},
			status: StatusUnknown, err: ".gr has no public lookup service",
		},
		{
			name: "a TLD with no lookup service can still be taken", domain: "x.gr",
			opts:   []ResolverOption{WithNSLookup(onlyRegistered("x.gr"))},
			status: StatusTaken, source: SourceDNS,
		},
		{
			name: "a TLD that does not exist", domain: "x.notarealtld",
			opts:   []ResolverOption{WithNSLookup(noDNS)},
			status: StatusUnknown, err: ".notarealtld is not a known TLD",
		},
		{
			name: "a subdomain is not sold by a registry", domain: "www.x.com",
			opts:   []ResolverOption{WithRDAPQuerier(rdapNotFound)},
			status: StatusUnknown, err: "not a name a registry sells",
		},
		{
			name: "a name under a private suffix", domain: "x.github.io",
			opts:   []ResolverOption{whoisReply("Domain not found.", nil)},
			status: StatusUnknown, err: "not a name a registry sells",
		},
		{
			name: "a second-level public suffix", domain: "x.co.uk",
			opts:   []ResolverOption{WithRDAPQuerier(rdapNotFound)},
			status: StatusAvailable, source: SourceRDAP,
		},
		{
			name: "malformed", domain: "@@@invalid###.com",
			opts:   []ResolverOption{WithRDAPQuerier(rdapNotFound)},
			status: StatusUnknown, err: "invalid domain",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := NewResolverService(fastRetries(), tc.opts...).CheckDomain(context.Background(), tc.domain)
			assert.Equal(t, tc.status, v.Status)
			if tc.err != "" {
				assert.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.source, v.Source)
			assert.NotEmpty(t, v.Details)
		})
	}
}

func TestCheckDomain_ConfirmWHOIS(t *testing.T) {
	for reply, want := range map[string]Status{
		"No match for x.com":                     StatusAvailable,
		"Domain Name: x.com\nRegistrar: Example": StatusTaken,
		"something else entirely":                StatusUnknown,
	} {
		s := NewResolverService(fastRetries(), WithRDAPQuerier(rdapNotFound), whoisReply(reply, nil))
		l := &lookup{ctx: context.Background(), domain: "x.com", route: s.table.Lookup("x.com")}
		l.route.ConfirmWHOIS = true
		got := make(chan Status, 1)
		l.finish = func(v Verdict, _ error) { got <- v.Status }
		s.askRDAP(l)
		assert.Equal(t, want, <-got, reply)
	}
}

func TestCheckDomain_RetriesTemporaryFailures(t *testing.T) {
	app := fastRetries()
	app.Config.MaxRetries = 1
	tries := 0
	s := NewResolverService(app, WithRDAPQuerier(rdapFunc(func(r *rdap.Request) (*rdap.Response, error) {
		if tries++; tries == 1 {
			return nil, errors.New("i/o timeout")
		}
		return rdapNotFound(r)
	})))
	v, err := s.CheckDomain(context.Background(), "x.com")
	require.NoError(t, err)
	assert.Equal(t, StatusAvailable, v.Status)
	assert.Equal(t, 2, tries)
}

func TestCheckDomain_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewResolverService(config.NewTldxContext(), WithRDAPQuerier(rdapFound)).CheckDomain(ctx, "x.com")
	assert.ErrorIs(t, err, context.Canceled)
}

func TestForSale(t *testing.T) {
	record := func(_ context.Context, name string) ([]string, error) {
		if name == "_for-sale.sale.com" {
			return []string{"v=FORSALE1;fval=USD750"}, nil
		}
		return nil, errNXDOMAIN
	}
	broken := func(context.Context, string) ([]string, error) { return nil, errors.New("SERVFAIL") }
	check := func(set func(*config.TldxConfigOptions), domain string, opts ...ResolverOption) (Verdict, error) {
		app := fastRetries()
		set(app.Config)
		return NewResolverService(app, opts...).CheckDomain(context.Background(), domain)
	}
	forSale := func(c *config.TldxConfigOptions) { c.CheckForSale = true }
	onlyForSale := func(c *config.TldxConfigOptions) { c.CheckForSale, c.OnlyForSale = true, true }

	t.Run("added to a taken domain", func(t *testing.T) {
		v, err := check(forSale, "sale.com", WithRDAPQuerier(rdapFound), WithTXTLookup(record))
		require.NoError(t, err)
		require.NotNil(t, v.ForSale)
		assert.Equal(t, "USD 750", v.ForSale.Prices[0].String())
	})
	t.Run("off by default", func(t *testing.T) {
		v, _ := check(func(*config.TldxConfigOptions) {}, "sale.com", WithRDAPQuerier(rdapFound), WithTXTLookup(record))
		assert.Nil(t, v.ForSale)
	})
	t.Run("not looked up for an available domain", func(t *testing.T) {
		v, _ := check(forSale, "free.com", WithRDAPQuerier(rdapNotFound), WithTXTLookup(
			func(context.Context, string) ([]string, error) { t.Error("unexpected TXT lookup"); return nil, nil }))
		assert.Equal(t, StatusAvailable, v.Status)
	})
	t.Run("a failed TXT lookup does not change the verdict", func(t *testing.T) {
		v, err := check(forSale, "sale.com", WithRDAPQuerier(rdapFound), WithTXTLookup(broken))
		require.NoError(t, err)
		assert.Equal(t, StatusTaken, v.Status)
	})

	mustNotAsk := []ResolverOption{WithRDAPQuerier(rdapFunc(func(*rdap.Request) (*rdap.Response, error) {
		panic("the registry must not be asked")
	}))}
	t.Run("only for sale asks DNS alone", func(t *testing.T) {
		v, err := check(onlyForSale, "sale.com", append(mustNotAsk, WithTXTLookup(record))...)
		require.NoError(t, err)
		assert.Equal(t, StatusTaken, v.Status)
		assert.NotNil(t, v.ForSale)
	})
	t.Run("only for sale leaves other names unchecked", func(t *testing.T) {
		v, err := check(onlyForSale, "other.com", append(mustNotAsk, WithTXTLookup(record))...)
		require.NoError(t, err)
		assert.Equal(t, StatusUnknown, v.Status)
	})
	t.Run("only for sale reports a failed lookup", func(t *testing.T) {
		_, err := check(onlyForSale, "sale.com", append(mustNotAsk, WithTXTLookup(broken))...)
		assert.ErrorContains(t, err, "for-sale lookup failed")
	})
}

func TestStreaming(t *testing.T) {
	t.Run("no specs", func(t *testing.T) {
		for range NewResolverService(config.NewTldxContext(), WithRDAPQuerier(rdapFound)).
			CheckDomainsStreaming(context.Background(), nil) {
			t.Error("unexpected result")
		}
	})

	t.Run("every spec gets one result that keeps its fields", func(t *testing.T) {
		app := config.NewTldxContext()
		app.Config.ConcurrencyLimit, app.Config.DNSConcurrency = 0, 0
		specs := simNames(50, 0, "com")
		specs[0].Keyword, specs[0].Prefix, specs[0].Suffix = "k", "p", "s"
		seen := map[string]DomainResult{}
		for r := range NewResolverService(app, WithRDAPQuerier(rdapNotFound)).CheckDomainsStreaming(context.Background(), specs) {
			assert.NotContains(t, seen, r.Domain)
			assert.True(t, r.Available)
			seen[r.Domain] = r
		}
		assert.Len(t, seen, len(specs))
		r := seen[specs[0].Domain]
		assert.Equal(t, []string{"k", "p", "s", "com"}, []string{r.Keyword, r.Prefix, r.Suffix, r.TLD})
	})

	t.Run("cancelling ends a run that is stuck behind a rate limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{verisign: {allowed: 1, window: time.Hour, retryAfter: "20"}})()
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(2*time.Second, cancel)
			start := time.Now()
			for range w.service(config.NewTldxContext()).CheckDomainsStreaming(ctx, simNames(500, 0, "com")) {
			}
			assert.Less(t, time.Since(start), 3*time.Second)
		})
	})
}

func TestRateLimits(t *testing.T) {
	t.Run("GoDaddy's 403 page slows the queue instead of failing names", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{"rdap.nic.design": {allowed: 10, window: 5 * time.Second, forbid: true}})()
			res := simulate(config.NewTldxContext(), w, simNames(60, 0, "design"), 0)
			assert.Equal(t, 60, res.available)
			assert.Less(t, w.rdap["rdap.nic.design"].refused, 15)
		})
	})

	t.Run("a day-long block is obeyed, remembered, and falls back to WHOIS", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := &simServer{allowed: 1, window: 48 * time.Hour, retryAfter: "85171"}
			w := fastDNS(map[string]*simServer{verisign: server})()
			server = w.rdap[verisign]
			store := memoryCooldowns{}
			remember := func(s *ResolverService) { s.cooldowns = store }

			run := func(n int) (available int, errs []string) {
				s := w.service(config.NewTldxContext(), remember)
				for r := range s.CheckDomainsStreaming(context.Background(), simNames(n, 0, "com")) {
					if r.Available {
						available++
					} else {
						errs = append(errs, r.Error.Error())
					}
				}
				return
			}
			available, _ := run(40)
			assert.Equal(t, 40, available, "WHOIS should answer")
			assert.LessOrEqual(t, server.requests, 16, "only requests already in flight may follow the block")
			assert.WithinDuration(t, time.Now().Add(85171*time.Second), store["rdap "+verisign].Until, time.Minute)

			before := server.requests
			w.whois = nil
			_, errs := run(5)
			assert.Equal(t, before, server.requests, "the next run must not ask again")
			require.Len(t, errs, 5)
			assert.Contains(t, errs[0], "asked not to be queried again before")
		})
	})

	t.Run("a server that never recovers is given up on", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{verisign: {allowed: 1, window: 48 * time.Hour}})()
			w.whois = nil
			res := simulate(config.NewTldxContext(), w, simNames(100, 0, "com"), 0)
			assert.Equal(t, 99, res.unknown)
			assert.Less(t, res.elapsed, 2*time.Minute)
		})
	})

	t.Run("a queue that was idle is not given up on at its first limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{verisign: {allowed: 5, window: 10 * time.Second}})()
			w.whois = nil
			s := w.service(config.NewTldxContext())
			for range 2 {
				for r := range s.CheckDomainsStreaming(context.Background(), simNames(20, 0, "com")) {
					assert.NoError(t, r.Error)
				}
				time.Sleep(time.Hour)
			}
		})
	})

	t.Run("searches that share queues share the limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{google: {allowed: 8, window: 5 * time.Second}})()
			queues := NewQueues()
			var done sync.WaitGroup
			for range 4 {
				done.Go(func() {
					s := w.service(config.NewTldxContext(), WithQueues(queues))
					for r := range s.CheckDomainsStreaming(context.Background(), simNames(10, 0, "dev")) {
						assert.NoError(t, r.Error)
					}
				})
			}
			done.Wait()
			assert.LessOrEqual(t, w.rdap[google].refused, 1)
		})
	})

	t.Run("a shared queue tries a failed server again later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{verisign: {down: true}})()
			w.whois = nil
			queues := NewQueues()
			check := func() int {
				s := w.service(config.NewTldxContext(), WithQueues(queues))
				available := 0
				for r := range s.CheckDomainsStreaming(context.Background(), simNames(20, 0, "com")) {
					if r.Available {
						available++
					}
				}
				return available
			}
			assert.Equal(t, 0, check())
			w.rdap[verisign].down = false
			time.Sleep(2 * downFor)
			assert.Equal(t, 20, check())
		})
	})

	t.Run("a long wait is mentioned once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{google: {}})()
			var mu sync.Mutex
			var notices []string
			s := w.service(config.NewTldxContext(), WithNotice(func(n string) {
				mu.Lock()
				defer mu.Unlock()
				notices = append(notices, n)
			}))
			for range s.CheckDomainsStreaming(context.Background(), simNames(100, 0, "dev")) {
			}
			synctest.Wait()
			require.Len(t, notices, 1)
			assert.Contains(t, notices[0], "Google Registry")
		})
	})
}

func TestOutages(t *testing.T) {
	const design = "rdap.nic.design"
	search := func(w *simWorld, store memoryCooldowns, specs []DomainSpec) ([]Outage, time.Duration) {
		s := w.service(config.NewTldxContext(), func(s *ResolverService) { s.cooldowns = store })
		start := time.Now()
		for range s.CheckDomainsStreaming(context.Background(), specs) {
		}
		return s.Outages(), time.Since(start)
	}

	t.Run("none when all is well", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			got, _ := search(fastDNS(map[string]*simServer{verisign: verisignSim})(), memoryCooldowns{}, simNames(20, 0.5, "com"))
			assert.Empty(t, got)
		})
	})

	t.Run("a block with an end time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{verisign: {allowed: 1, window: 48 * time.Hour, retryAfter: "7200"}})()
			got, _ := search(w, memoryCooldowns{}, simNames(30, 0, "com", "net"))
			require.Len(t, got, 1)
			o := got[0]
			assert.Equal(t, "Verisign", o.Registry)
			assert.True(t, o.Blocked)
			assert.False(t, o.Estimated)
			assert.WithinDuration(t, time.Now().Add(2*time.Hour), *o.Until, time.Minute)
			assert.Equal(t, []string{"com", "net"}, o.TLDs)
			assert.Equal(t, 59, o.Names)
			assert.Zero(t, o.Unknown, "WHOIS answered them")
			assert.Contains(t, o.String(), "Verisign is refusing RDAP lookups from your network after too many requests, until ")
			assert.Contains(t, o.String(), "Affects .com, .net: 59 name(s) were answered another way.")
		})
	})

	t.Run("a block without an end time is remembered too", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{design: {allowed: 1, window: time.Hour, forbid: true}})()
			w.whois = nil
			store := memoryCooldowns{}
			got, _ := search(w, store, simNames(10, 0, "design"))
			require.NotEmpty(t, got)
			assert.Equal(t, "GoDaddy Registry", got[0].Registry)
			assert.True(t, got[0].Estimated)
			assert.Equal(t, 9, got[0].Unknown)
			assert.Contains(t, got[0].String(), "did not say for how long")

			before := w.rdap[design].requests
			got, took := search(w, store, simNames(5, 0, "design"))
			assert.Equal(t, before, w.rdap[design].requests)
			assert.Less(t, took, 20*time.Second, "the next search must not wait the block out again")
			require.NotEmpty(t, got)
			assert.True(t, got[0].Blocked)

			time.Sleep(time.Hour)
			_, _ = search(w, store, simNames(1, 0, "design"))
			assert.Greater(t, w.rdap[design].requests, before, "it is asked again once the time is up")
		})
	})

	t.Run("a dead server", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := fastDNS(map[string]*simServer{afnic: {down: true}})()
			got, _ := search(w, memoryCooldowns{}, simNames(50, 0, "fr"))
			require.Len(t, got, 1)
			assert.False(t, got[0].Blocked)
			assert.Nil(t, got[0].Until)
			assert.Contains(t, got[0].String(), "rdap.nic.fr is not responding to RDAP lookups.")
		})
	})
}

type memoryCooldowns map[string]registry.Block

func (m memoryCooldowns) Get(key string) (registry.Block, bool) {
	b, ok := m[key]
	return b, ok && b.Until.After(time.Now())
}
func (m memoryCooldowns) Save(key string, b registry.Block) { m[key] = b }

func TestChaos(t *testing.T) {
	for seed := range uint64(150) {
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 1))
			var mu sync.Mutex
			roll := func(p float64) bool {
				mu.Lock()
				defer mu.Unlock()
				return rng.Float64() < p
			}
			flaky := rng.Float64() * 0.9

			w := &simWorld{whois: &simServer{}, dnsLatency: 5 * time.Millisecond, rdap: map[string]*simServer{
				verisign: {latency: 20 * time.Millisecond, allowed: 1 + rng.IntN(40), window: 5 * time.Second},
			}}
			junk := []string{"", "<html>busy</html>", "Error: rate limit exceeded", "No data may be reused.", "service unavailable"}
			live := liveRDAP{http: newSimClient(w)}

			s := NewResolverService(config.NewTldxContext(),
				WithNSLookup(func(ctx context.Context, name string) ([]string, error) {
					if roll(flaky) {
						return nil, errors.New("SERVFAIL")
					}
					return w.lookupNS(ctx, name)
				}),
				WithRDAPQuerier(rdapFunc(func(r *rdap.Request) (*rdap.Response, error) {
					for _, text := range []string{"i/o timeout", "404 proxy", "No RDAP servers responded successfully"} {
						if roll(flaky / 3) {
							return nil, errors.New(text)
						}
					}
					return live.Do(r)
				})),
				WithWhoisFetcher(func(domain string, _ ...string) (string, error) {
					if roll(flaky) {
						return junk[int(seed)%len(junk)], nil
					}
					return w.fetchWHOIS(domain)
				}),
			)

			specs := simNames(40, 0.4, "com")
			for i := range 10 {
				specs = append(specs, DomainSpec{Domain: fmt.Sprintf("hidden%d.com", i), TLD: "com"})
			}
			got := 0
			for r := range s.CheckDomainsStreaming(context.Background(), specs) {
				got++
				switch want := registered(r.Domain); {
				case r.Error != nil:
					assert.Equal(t, StatusUnknown, r.Status)
					assert.False(t, r.Available)
				case r.Available == want:
					t.Errorf("seed %d: %s reported %s by %s", seed, r.Domain, r.Status, r.Source)
				}
			}
			assert.Equal(t, len(specs), got, "seed %d", seed)
		})
	}
}

type fakeRegistrar struct {
	offers map[string]Offer
	err    error
	delay  time.Duration

	mu      sync.Mutex
	batches [][]string
}

func (f *fakeRegistrar) Name() string   { return "Registrar" }
func (f *fakeRegistrar) BatchSize() int { return 20 }
func (f *fakeRegistrar) Check(_ context.Context, domains []string) (map[string]Offer, error) {
	f.mu.Lock()
	f.batches = append(f.batches, domains)
	f.mu.Unlock()
	time.Sleep(f.delay)
	return f.offers, f.err
}

func TestVerify(t *testing.T) {
	run := func(f *fakeRegistrar, specs []DomainSpec) map[string]DomainResult {
		out := map[string]DomainResult{}
		w := fastDNS(map[string]*simServer{verisign: verisignSim})()
		for r := range w.service(config.NewTldxContext(), WithVerifier(f)).CheckDomainsStreaming(context.Background(), specs) {
			out[r.Domain] = r
		}
		return out
	}
	names := func(domains ...string) (specs []DomainSpec) {
		for _, d := range domains {
			specs = append(specs, DomainSpec{Domain: d})
		}
		return specs
	}

	t.Run("offers are applied", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := &fakeRegistrar{offers: map[string]Offer{
				"free1.com": {Kind: OfferStandard, Price: &Price{Currency: "USD", Registration: "10.44"}, URL: "https://buy/free1.com"},
				"free2.com": {Kind: OfferPremium},
				"free3.com": {Kind: OfferRefused, Reason: "domain_unavailable"},
			}}
			got := run(f, names("free1.com", "free2.com", "free3.com", "free4.com", "taken1.com"))

			assert.Equal(t, "USD 10.44", got["free1.com"].Price.String())
			assert.Equal(t, "https://buy/free1.com", got["free1.com"].AsEncodable().RegisterURL)
			assert.True(t, got["free2.com"].Available)
			assert.True(t, got["free2.com"].Premium)
			assert.Equal(t, StatusReserved, got["free3.com"].Status)
			assert.False(t, got["free3.com"].Available)
			assert.True(t, got["free4.com"].Available)
			assert.Contains(t, got["free4.com"].Details, "not verified")
			assert.Equal(t, StatusTaken, got["taken1.com"].Status)
			for _, b := range f.batches {
				assert.NotContains(t, b, "taken1.com")
			}
		})
	})

	t.Run("names are sent in batches", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := &fakeRegistrar{}
			got := run(f, simNames(100, 0, "com"))
			assert.Len(t, got, 100)
			assert.LessOrEqual(t, len(f.batches), 7)
			for _, b := range f.batches {
				assert.LessOrEqual(t, len(b), 20)
			}
		})
	})

	t.Run("a slow registrar is mentioned once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			var notices []string
			w := fastDNS(map[string]*simServer{verisign: verisignSim})()
			s := w.service(config.NewTldxContext(), WithVerifier(&fakeRegistrar{delay: time.Minute}), WithNotice(func(n string) {
				mu.Lock()
				defer mu.Unlock()
				notices = append(notices, n)
			}))
			for range s.CheckDomainsStreaming(context.Background(), simNames(60, 0, "com")) {
			}
			synctest.Wait()
			require.Len(t, notices, 1)
			assert.Contains(t, notices[0], "Registrar limits how fast names can be checked")
		})
	})

	t.Run("a registrar failure keeps the registry's answer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			got := run(&fakeRegistrar{err: errors.New("bad token")}, names("free1.com"))
			assert.True(t, got["free1.com"].Available)
			assert.Contains(t, got["free1.com"].Details, "not verified: bad token")
		})
	})
}

func TestAsEncodable(t *testing.T) {
	failed := DomainResult{Domain: "x.com", Available: true, Error: errors.New("lookup failed")}.AsEncodable()
	assert.False(t, failed.Available, "a failed lookup must not read as available")
	assert.Equal(t, StatusUnknown, failed.Status)
	assert.Equal(t, "lookup failed", failed.Error)

	assert.Equal(t, StatusAvailable, DomainResult{Available: true}.AsEncodable().Status)
	assert.Equal(t, StatusTaken, DomainResult{}.AsEncodable().Status)
}

func TestRegistrable(t *testing.T) {
	for in, want := range map[string]string{
		"x.com": "x.com", "www.x.com": "x.com", "x.co.uk": "x.co.uk", "a.x.co.uk": "x.co.uk",
		"x.github.io": "github.io", "com": "", "x.notarealtld": "x.notarealtld",
	} {
		assert.Equal(t, want, registrable(in), in)
	}
	assert.True(t, strings.HasPrefix(randomLabel(), "tldx-"))
}
