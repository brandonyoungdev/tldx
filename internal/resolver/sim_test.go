package resolver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
)

type simServer struct {
	latency    time.Duration
	allowed    int
	window     time.Duration
	retryAfter string
	forbid     bool
	down       bool

	mu          sync.Mutex
	windowStart time.Time
	used        int
	requests    int
	refused     int
}

func (s *simServer) admit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	if s.allowed == 0 {
		return true
	}
	if now := time.Now(); now.Sub(s.windowStart) >= s.window {
		s.windowStart, s.used = now, 0
	}
	if s.used++; s.used > s.allowed {
		s.refused++
		return false
	}
	return true
}

type simWorld struct {
	dnsLatency time.Duration
	rdap       map[string]*simServer
	whois      *simServer

	mu         sync.Mutex
	dnsQueries int
}

func registered(name string) bool {
	return strings.HasPrefix(name, "taken") || strings.HasPrefix(name, "hidden")
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *simWorld) RoundTrip(req *http.Request) (*http.Response, error) {
	server, ok := w.rdap[req.URL.Host]
	if !ok {
		return nil, fmt.Errorf("simulation has no server %q", req.URL.Host)
	}
	if err := sleep(req.Context(), server.latency); err != nil {
		return nil, err
	}
	if server.down {
		server.admit()
		return nil, errors.New("connection refused")
	}

	name := req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:]
	code, body := http.StatusNotFound, `{"errorCode":404}`
	header := http.Header{}
	switch {
	case !server.admit():
		code, body = http.StatusTooManyRequests, "<html>slow down</html>"
		if server.retryAfter != "" {
			header.Set("Retry-After", server.retryAfter)
		}
		if server.forbid {
			code, body = http.StatusForbidden, "<HTML><TITLE>Number of allowed queries exceeded. </TITLE></HTML>"
		}
	case registered(name):
		code, body = http.StatusOK, fmt.Sprintf(`{"objectClassName":"domain","ldhName":%q,"status":["active"]}`, name)
	}
	return &http.Response{
		StatusCode: code, Status: http.StatusText(code), Header: header, Request: req,
		Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (w *simWorld) lookupNS(ctx context.Context, name string) ([]string, error) {
	w.mu.Lock()
	w.dnsQueries++
	w.mu.Unlock()
	if err := sleep(ctx, w.dnsLatency); err != nil {
		return nil, err
	}
	if strings.HasPrefix(name, "taken") {
		return []string{"ns1.example.net."}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (w *simWorld) fetchWHOIS(domain string, _ ...string) (string, error) {
	if w.whois == nil {
		return "", errors.New("connection refused")
	}
	time.Sleep(w.whois.latency)
	switch {
	case w.whois.down:
		return "", errors.New("connection refused")
	case !w.whois.admit():
		return "Error: rate limit exceeded", nil
	case registered(domain):
		return "Domain Name: " + domain + "\nRegistrar: Example Registrar\nCreation Date: 2001-01-01\n", nil
	default:
		return "No match for " + domain, nil
	}
}

func (w *simWorld) service(app *config.TldxContext, opts ...ResolverOption) *ResolverService {
	return NewResolverService(app, append([]ResolverOption{
		WithRDAPQuerier(liveRDAP{http: newSimClient(w)}),
		WithWhoisFetcher(w.fetchWHOIS),
		WithNSLookup(w.lookupNS),
		WithTXTLookup(func(ctx context.Context, name string) ([]string, error) {
			if err := sleep(ctx, w.dnsLatency); err != nil {
				return nil, err
			}
			return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
		}),
	}, opts...)...)
}

func simNames(count int, takenShare float64, tlds ...string) []DomainSpec {
	var specs []DomainSpec
	for i := range count {
		kind := "free"
		if float64(i%100) < takenShare*100 {
			kind = "taken"
		}
		for _, tld := range tlds {
			specs = append(specs, DomainSpec{Domain: fmt.Sprintf("%s%d.%s", kind, i, tld), TLD: tld})
		}
	}
	return specs
}

type simResult struct {
	elapsed                          time.Duration
	tldDone                          map[string]time.Duration
	available, taken, unknown, wrong int
}

func simulate(app *config.TldxContext, w *simWorld, specs []DomainSpec, limit int) simResult {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	res := simResult{tldDone: map[string]time.Duration{}}
	results := w.service(app).CheckDomainsStreaming(ctx, specs)
	for r := range results {
		switch {
		case r.Error != nil:
			res.unknown++
		case r.Available:
			res.available++
			if registered(r.Domain) {
				res.wrong++
			}
		default:
			res.taken++
			if !registered(r.Domain) {
				res.wrong++
			}
		}
		res.elapsed = time.Since(start)
		res.tldDone[r.TLD] = res.elapsed
		if limit > 0 && res.available >= limit {
			break
		}
	}
	cancel()
	for range results {
	}
	return res
}

const (
	verisign = "rdap.verisign.com"
	google   = "pubapi.registry.google"
	afnic    = "rdap.nic.fr"
)

type scenario struct {
	name  string
	world func() *simWorld
	specs []DomainSpec
	limit int
	// Raise a budget only to accept a slowdown.
	maxElapsed  time.Duration
	maxRequests int
	maxUnknown  int
	focus       string
	before      string
}

func fastDNS(rdap map[string]*simServer) func() *simWorld {
	return func() *simWorld {
		servers := make(map[string]*simServer, len(rdap))
		for host, s := range rdap {
			servers[host] = &simServer{
				latency: s.latency, allowed: s.allowed, window: s.window,
				retryAfter: s.retryAfter, forbid: s.forbid, down: s.down,
			}
		}
		return &simWorld{
			dnsLatency: 60 * time.Millisecond,
			rdap:       servers,
			whois:      &simServer{latency: 300 * time.Millisecond},
		}
	}
}

var verisignSim = &simServer{latency: 135 * time.Millisecond}

var scenarios = []scenario{
	{
		name:   "1,000 .com names, 90% taken",
		world:  fastDNS(map[string]*simServer{verisign: verisignSim}),
		specs:  simNames(1000, 0.9, "com"),
		before: "12.4s", maxElapsed: 1300 * time.Millisecond, maxRequests: 110,
	},
	{
		name:   "1,000 .com names, all free",
		world:  fastDNS(map[string]*simServer{verisign: verisignSim}),
		specs:  simNames(1000, 0, "com"),
		before: "12.4s", maxElapsed: 10 * time.Second, maxRequests: 1010,
	},
	{
		name: ".com while .fr takes 5s per answer",
		world: fastDNS(map[string]*simServer{
			verisign: verisignSim,
			afnic:    {latency: 5 * time.Second},
		}),
		specs:  simNames(200, 0.5, "com", "fr"),
		focus:  "com",
		before: "67.9s", maxElapsed: 1300 * time.Millisecond, maxRequests: 210,
	},
	{
		name: "300 .dev names, 90% taken, strict rate limit",
		world: fastDNS(map[string]*simServer{
			google: {latency: 150 * time.Millisecond, allowed: 8, window: 5 * time.Second},
		}),
		specs:  simNames(300, 0.9, "dev"),
		before: "70s", maxElapsed: 26 * time.Second, maxRequests: 36,
	},
	{
		name: "300 .fr names, 80% taken, unexpectedly strict",
		world: fastDNS(map[string]*simServer{
			afnic: {latency: 150 * time.Millisecond, allowed: 20, window: 10 * time.Second},
		}),
		specs:  simNames(300, 0.8, "fr"),
		before: "61s", maxElapsed: 48 * time.Second, maxRequests: 90,
	},
	{
		name:   "stop at 10 available of 5,000",
		world:  fastDNS(map[string]*simServer{verisign: verisignSim}),
		specs:  simNames(5000, 0.9, "com"),
		limit:  10,
		before: "1.3s", maxElapsed: 300 * time.Millisecond, maxRequests: 20,
	},
	{
		name: "200 .fr names, 50% taken, RDAP server down",
		world: fastDNS(map[string]*simServer{
			afnic: {latency: 100 * time.Millisecond, down: true},
		}),
		specs:  simNames(200, 0.5, "fr"),
		before: "62s", maxElapsed: 22 * time.Second, maxRequests: 130,
	},
}

func TestSimulatedSpeed(t *testing.T) {
	var report strings.Builder
	report.WriteString("| Scenario | Before | Now | Budget | Registry requests | Unknown | Wrong |\n|---|---|---|---|---|---|---|\n")

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := sc.world()
				app := config.NewTldxContext()
				res := simulate(app, w, sc.specs, sc.limit)

				elapsed := res.elapsed
				if sc.focus != "" {
					elapsed = res.tldDone[sc.focus]
				}
				requests := w.whois.requests
				for _, s := range w.rdap {
					requests += s.requests
				}
				fmt.Fprintf(&report, "| %s | %s | %.1fs | %.1fs | %d | %d | %d |\n", sc.name, sc.before,
					elapsed.Seconds(), sc.maxElapsed.Seconds(), requests, res.unknown, res.wrong)

				if res.wrong > 0 {
					t.Errorf("%d wrong answers", res.wrong)
				}
				if res.unknown > sc.maxUnknown {
					t.Errorf("%d unknown, want at most %d", res.unknown, sc.maxUnknown)
				}
				if elapsed > sc.maxElapsed {
					t.Errorf("took %v, budget is %v", elapsed, sc.maxElapsed)
				}
				if requests > sc.maxRequests {
					t.Errorf("made %d registry requests, budget is %d", requests, sc.maxRequests)
				}
			})
		})
	}

	t.Log("\n" + report.String())
	if path := os.Getenv("TLDX_BENCH_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(report.String()), 0o644); err != nil {
			t.Error(err)
		}
	}
}

func newSimClient(w *simWorld) *http.Client { return &http.Client{Transport: w} }
