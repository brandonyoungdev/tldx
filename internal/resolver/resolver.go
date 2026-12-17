// Package resolver decides whether domains are registered.
package resolver

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/registry"
	"github.com/brandonyoungdev/tldx/internal/validate"
	"golang.org/x/net/publicsuffix"
)

const (
	forSaleTimeout = 5 * time.Second

	defaultConcurrency    = 15
	defaultDNSConcurrency = 100

	maxInFlight = 2000
)

// ResolverOption configures a ResolverService.
type ResolverOption func(*ResolverService)

// WithRDAPQuerier injects a custom RDAP querier (for testing).
func WithRDAPQuerier(q rdapQuerier) ResolverOption {
	return func(s *ResolverService) { s.rdapQuerier = q }
}

// WithWhoisFetcher injects a custom WHOIS fetch function (for testing).
func WithWhoisFetcher(fn func(string, ...string) (string, error)) ResolverOption {
	return func(s *ResolverService) { s.whoisFn = fn }
}

// WithNSLookup injects a custom DNS NS lookup function (for testing).
func WithNSLookup(fn func(context.Context, string) ([]string, error)) ResolverOption {
	return func(s *ResolverService) { s.nsLookupFn = fn }
}

// WithTXTLookup injects a custom DNS TXT lookup function (for testing).
func WithTXTLookup(fn func(context.Context, string) ([]string, error)) ResolverOption {
	return func(s *ResolverService) { s.txtLookupFn = fn }
}

func WithVerifier(v Verifier) ResolverOption {
	return func(s *ResolverService) { s.verifier = v }
}

func WithQueues(q *Queues) ResolverOption {
	return func(s *ResolverService) { s.lanes = q }
}

func WithNotice(fn func(string)) ResolverOption {
	return func(s *ResolverService) { s.notice = fn }
}

type cooldownStore interface {
	Get(key string) (registry.Block, bool)
	Save(key string, b registry.Block)
}

type ResolverService struct {
	app         *config.TldxContext
	table       *registry.Table
	rdapQuerier rdapQuerier
	whoisFn     whoisFunc
	nsLookupFn  lookupFunc
	txtLookupFn lookupFunc
	verifier    Verifier
	notice      func(string)
	cooldowns   cooldownStore

	dns     *dnsStage
	lanes   *Queues
	outages outages
}

// Replacing any source switches off the ones not replaced.
func NewResolverService(app *config.TldxContext, opts ...ResolverOption) *ResolverService {
	s := &ResolverService{app: app, table: registry.Default()}
	for _, opt := range opts {
		opt(s)
	}
	if s.rdapQuerier == nil && s.whoisFn == nil && s.nsLookupFn == nil && s.txtLookupFn == nil {
		s.rdapQuerier = liveRDAP{http: &http.Client{Transport: newTransport(s.concurrency())}}
		s.whoisFn = liveWHOIS
		s.nsLookupFn = lookupNS
		s.txtLookupFn = net.DefaultResolver.LookupTXT
		s.cooldowns = registry.LoadCooldowns()
	}
	s.dns = newDNSStage(s.nsLookupFn)
	if s.lanes == nil {
		s.lanes = NewQueues()
	}
	return s
}

func newTransport(perHost int) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = perHost
	return t
}

func (s *ResolverService) concurrency() int {
	if n := s.app.Config.ConcurrencyLimit; n > 0 {
		return n
	}
	return defaultConcurrency
}

func (s *ResolverService) newLane(service Source, backend string) *lane {
	isWHOIS := service == SourceWHOIS
	limits := registry.RDAPLimits(backend)
	if isWHOIS {
		limits = registry.WHOISLimits(backend)
	}
	limits.Concurrency = min(limits.Concurrency, s.concurrency())

	l := newLane(s.table.Operator(string(service), backend), limits)
	l.retries = max(s.app.Config.MaxRetries, 0)
	if isWHOIS {
		l.retries = min(l.retries, 1)
	}
	l.backoff = s.backoff
	l.notice = s.notice
	if s.cooldowns != nil {
		key := registry.CooldownKey(string(service), backend)
		if b, ok := s.cooldowns.Get(key); ok {
			l.down, l.downEnds = &serverError{block: &b}, b.Until
		}
		l.blocked = func(b registry.Block) { s.cooldowns.Save(key, b) }
	}
	return l
}

func (s *ResolverService) backoff(try int) time.Duration {
	ceiling := s.app.Config.InitialBackoff
	for range try - 1 {
		ceiling = min(time.Duration(float64(ceiling)*s.app.Config.BackoffFactor), s.app.Config.MaxBackoff)
	}
	return time.Duration(rand.Float64() * float64(ceiling))
}

type lookup struct {
	ctx      context.Context
	domain   string
	route    registry.Route
	finish   func(Verdict, error)
	problems []error
	outages  []*Outage
}

func (s *ResolverService) start(ctx context.Context, domain string, finish func(Verdict, error)) {
	if !validate.IsValidDomainOrKeyword(domain) || !strings.Contains(domain, ".") {
		finish(Verdict{Status: StatusUnknown}, errors.New("invalid domain"))
		return
	}
	if err := ctx.Err(); err != nil {
		finish(Verdict{Status: StatusUnknown}, err)
		return
	}
	domain = strings.ToLower(domain)
	if base := registrable(domain); base != domain {
		finish(Verdict{Status: StatusUnknown}, fmt.Errorf("%s is not a name a registry sells", domain))
		return
	}
	if s.onlyNeedsForSale() {
		finish(s.checkOnlyForSale(ctx, domain))
		return
	}

	_, parent, _ := strings.Cut(domain, ".")
	if s.dns.delegated(ctx, domain, parent) {
		s.settle(ctx, domain, Verdict{
			Status:  StatusTaken,
			Source:  SourceDNS,
			Details: "DNS: has name servers",
		}, finish)
		return
	}

	l := &lookup{ctx: ctx, domain: domain, route: s.table.Lookup(domain), finish: finish}
	if !l.route.Exists && l.route.RDAP == "" {
		finish(Verdict{Status: StatusUnknown}, fmt.Errorf(".%s is not a known TLD", l.route.TLD))
		return
	}
	if l.route.Closed != "" {
		finish(Verdict{Status: StatusReserved, Source: SourceTLD, Details: l.route.Closed}, nil)
		return
	}
	s.askRDAP(l)
}

// registrable returns the part of a name that a registry sells.
func registrable(domain string) string {
	suffix, icann := publicsuffix.PublicSuffix(domain)
	for !icann && strings.Contains(suffix, ".") {
		_, suffix, _ = strings.Cut(suffix, ".")
		suffix, icann = publicsuffix.PublicSuffix(suffix)
	}
	rest := strings.TrimSuffix(domain, "."+suffix)
	if rest == domain {
		return ""
	}
	return rest[strings.LastIndexByte(rest, '.')+1:] + "." + suffix
}

func (s *ResolverService) askRDAP(l *lookup) {
	if l.route.RDAP == "" || s.rdapQuerier == nil {
		s.askWHOIS(l)
		return
	}
	host := registry.Host(l.route.RDAP)
	backend := s.table.Backend(l.route.RDAP)
	s.lanes.get(SourceRDAP, backend, s.newLane).submit(&task{
		ctx: l.ctx,
		run: func() reply {
			v, r := s.queryRDAP(l.ctx, l.domain, l.route.RDAP)
			if r.kind != replyAnswered {
				return r
			}
			if v.Status == StatusAvailable && l.route.ConfirmWHOIS {
				l.problems = append(l.problems, errors.New("RDAP says it is free, but that needs confirming here"))
				s.askWHOIS(l)
				return r
			}
			s.answer(l, v)
			return r
		},
		abandon: func(err error) {
			l.problems = append(l.problems, describe(host, err))
			s.outages.hit(l, s.table, SourceRDAP, backend, err)
			s.askWHOIS(l)
		},
	})
}

func (s *ResolverService) askWHOIS(l *lookup) {
	if l.route.WHOIS == "" || s.whoisFn == nil || l.ctx.Err() != nil {
		s.giveUp(l)
		return
	}
	backend := s.table.Backend(l.route.WHOIS)
	s.lanes.get(SourceWHOIS, backend, s.newLane).submit(&task{
		ctx: l.ctx,
		run: func() reply {
			v, r := s.queryWHOIS(l.ctx, l.domain, l.route.WHOIS)
			if r.kind == replyAnswered {
				s.answer(l, v)
			}
			return r
		},
		abandon: func(err error) {
			l.problems = append(l.problems, describe(l.route.WHOIS, err))
			s.outages.hit(l, s.table, SourceWHOIS, backend, err)
			s.giveUp(l)
		},
	})
}

func (s *ResolverService) giveUp(l *lookup) {
	err := l.ctx.Err()
	if err == nil {
		s.outages.unanswered(l)
	}
	switch {
	case err != nil:
	case len(l.problems) > 0:
		err = errors.Join(l.problems...)
	default:
		err = &NoLookupError{TLD: l.route.TLD}
	}
	l.finish(Verdict{Status: StatusUnknown}, oneLine(err))
}

func describe(host string, err error) error {
	if _, ok := errors.AsType[*serverError](err); ok {
		return fmt.Errorf("%s: %w", host, err)
	}
	return err
}

func oneLine(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return multiError(joined.Unwrap())
	}
	return err
}

type multiError []error

func (m multiError) Error() string {
	parts := make([]string, len(m))
	for i, err := range m {
		parts[i] = err.Error()
	}
	return strings.Join(parts, "; ")
}

func (m multiError) Unwrap() []error { return m }

func (s *ResolverService) answer(l *lookup, v Verdict) {
	if v.Status == StatusAvailable {
		v.Eligibility = l.route.Eligibility
	}
	s.settle(l.ctx, l.domain, v, l.finish)
}

func (s *ResolverService) settle(ctx context.Context, domain string, v Verdict, finish func(Verdict, error)) {
	if v.Status == StatusTaken && s.app.Config.CheckForSale {
		v.ForSale, _ = s.lookupForSale(ctx, domain)
	}
	finish(v, nil)
}

func (s *ResolverService) onlyNeedsForSale() bool {
	return s.app.Config.OnlyForSale && !s.app.Config.OnlyAvailable && s.txtLookupFn != nil
}

func (s *ResolverService) checkOnlyForSale(ctx context.Context, domain string) (Verdict, error) {
	info, err := s.lookupForSale(ctx, domain)
	switch {
	case err != nil:
		return Verdict{Status: StatusUnknown}, err
	case info == nil:
		return Verdict{Status: StatusUnknown, Details: "No for-sale record; registration not checked"}, nil
	default:
		return Verdict{Status: StatusTaken, Source: SourceDNS, Details: "DNS: advertised for sale", ForSale: info}, nil
	}
}

func (s *ResolverService) CheckDomain(ctx context.Context, domain string) (Verdict, error) {
	for r := range s.CheckDomainsStreaming(ctx, []DomainSpec{{Domain: domain}}) {
		return Verdict{
			Status: r.Status, Premium: r.Premium, Price: r.Price,
			Source: r.Source, Details: r.Details, ForSale: r.ForSale,
			Eligibility: r.Eligibility,
		}, r.Error
	}
	return Verdict{Status: StatusUnknown}, ctx.Err()
}

func (s *ResolverService) CheckDomainsStreaming(ctx context.Context, specs []DomainSpec) <-chan DomainResult {
	results := make(chan DomainResult)

	go func() {
		defer close(results)
		stop := context.AfterFunc(ctx, s.lanes.dropCancelled)
		defer stop()

		send := func(r DomainResult) {
			select {
			case results <- r:
			case <-ctx.Done():
			}
		}

		var pending sync.WaitGroup
		deliver := func(r DomainResult) {
			send(r)
			pending.Done()
		}
		if s.verifier != nil {
			v := newVerifyStage(ctx, s.verifier, deliver, s.notice)
			defer v.close()
			deliver = v.submit
		}

		dnsSlots := make(chan struct{}, s.dnsConcurrency())
		inFlight := make(chan struct{}, maxInFlight)
		for _, spec := range specs {
			if !acquire(ctx, inFlight) {
				break
			}
			if !acquire(ctx, dnsSlots) {
				break
			}
			pending.Add(1)
			go func() {
				defer func() { <-dnsSlots }()
				s.start(ctx, spec.Domain, func(v Verdict, err error) {
					deliver(newResult(spec, v, err))
					<-inFlight
				})
			}()
		}
		pending.Wait()
	}()

	return results
}

func acquire(ctx context.Context, slots chan struct{}) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *ResolverService) dnsConcurrency() int {
	if n := s.app.Config.DNSConcurrency; n > 0 {
		return n
	}
	return defaultDNSConcurrency
}
