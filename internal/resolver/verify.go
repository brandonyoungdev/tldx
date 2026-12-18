package resolver

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const verifyWait = 250 * time.Millisecond

type Offer struct {
	Kind   OfferKind
	Price  *Price
	Reason string
	URL    string
}

type OfferKind int

const (
	OfferUnsupported OfferKind = iota
	OfferStandard
	OfferPremium
	OfferRefused
)

type Verifier interface {
	Name() string
	BatchSize() int
	Check(ctx context.Context, domains []string) (map[string]Offer, error)
}

type verifyStage struct {
	ctx      context.Context
	verifier Verifier
	deliver  func(DomainResult)
	notice   func(string)
	noticed  sync.Once

	mu    sync.Mutex
	batch []DomainResult
	timer *time.Timer
}

func newVerifyStage(ctx context.Context, v Verifier, deliver func(DomainResult), notice func(string)) *verifyStage {
	return &verifyStage{ctx: ctx, verifier: v, deliver: deliver, notice: notice}
}

func (s *verifyStage) submit(r DomainResult) {
	if !r.Available {
		s.deliver(r)
		return
	}
	s.mu.Lock()
	s.batch = append(s.batch, r)
	switch {
	case len(s.batch) >= s.verifier.BatchSize():
		s.flushLocked()
	case s.timer == nil:
		s.timer = time.AfterFunc(verifyWait, func() {
			s.mu.Lock()
			s.flushLocked()
			s.mu.Unlock()
		})
	}
	s.mu.Unlock()
}

func (s *verifyStage) flushLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if batch := s.batch; len(batch) > 0 {
		s.batch = nil
		go s.check(batch)
	}
}

func (s *verifyStage) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
}

func (s *verifyStage) check(batch []DomainResult) {
	domains := make([]string, len(batch))
	for i, r := range batch {
		domains[i] = strings.ToLower(r.Domain)
	}
	slow := time.AfterFunc(noticeAfter, func() {
		if s.notice != nil {
			s.noticed.Do(func() {
				s.notice(s.verifier.Name() + " limits how fast names can be checked, so verifying available names takes a while")
			})
		}
	})
	offers, err := s.verifier.Check(s.ctx, domains)
	slow.Stop()
	for i, r := range batch {
		s.deliver(applyOffer(r, offers[domains[i]], s.verifier.Name(), err))
	}
}

func applyOffer(r DomainResult, o Offer, registrar string, err error) DomainResult {
	if err != nil {
		r.Details = fmt.Sprintf("%s; not verified: %v", r.Details, err)
		return r
	}
	switch o.Kind {
	case OfferStandard:
		r.Price, r.Source, r.RegisterURL = o.Price, SourceRegistrar, o.URL
		r.Details = registrar + ": can be registered"
	case OfferPremium:
		r.Premium, r.Price, r.Source, r.RegisterURL = true, o.Price, SourceRegistrar, o.URL
		r.Details = registrar + ": available at a premium price"
	case OfferRefused:
		r.Available, r.Status, r.Source, r.Eligibility = false, StatusReserved, SourceRegistrar, ""
		r.Details = fmt.Sprintf("%s: cannot be registered (%s)", registrar, o.Reason)
	default:
		r.Details = fmt.Sprintf("%s; not verified: %s does not sell .%s", r.Details, registrar, r.Domain[strings.LastIndexByte(r.Domain, '.')+1:])
	}
	return r
}
