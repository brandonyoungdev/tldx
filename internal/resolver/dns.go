package resolver

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brandonyoungdev/tldx/internal/forsale"
)

const (
	dnsTimeout     = 3 * time.Second
	maxDNSFailures = 30
)

type lookupFunc func(context.Context, string) ([]string, error)

func lookupNS(ctx context.Context, name string) ([]string, error) {
	return nsHosts(net.DefaultResolver.LookupNS(ctx, name))
}

// LookupNS can return records along with an error.
func nsHosts(records []*net.NS, err error) ([]string, error) {
	if len(records) == 0 {
		return nil, err
	}
	hosts := make([]string, len(records))
	for i, r := range records {
		hosts[i] = r.Host
	}
	return hosts, nil
}

func isNotFound(err error) bool {
	dnsErr, ok := errors.AsType[*net.DNSError](err)
	return ok && dnsErr.IsNotFound
}

type dnsStage struct {
	lookup   lookupFunc
	failures atomic.Int32

	mu       sync.Mutex
	canaries map[string]*canary
}

type canary struct {
	done    chan struct{}
	trusted bool
}

func newDNSStage(lookup lookupFunc) *dnsStage {
	return &dnsStage{lookup: lookup, canaries: make(map[string]*canary)}
}

func (d *dnsStage) delegated(ctx context.Context, domain, parent string) bool {
	if d.lookup == nil || d.failures.Load() >= maxDNSFailures {
		return false
	}
	found, ok := d.query(ctx, domain)
	return ok && found && d.trusted(ctx, parent)
}

func (d *dnsStage) query(ctx context.Context, domain string) (found, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()

	// The trailing dot skips the system's search domains.
	hosts, err := d.lookup(ctx, domain+".")
	switch {
	case len(hosts) > 0:
		d.failures.Store(0)
		return true, true
	case err == nil, isNotFound(err):
		d.failures.Store(0)
		return false, true
	default:
		d.failures.Add(1)
		return false, false
	}
}

// trusted is false when the zone or resolver answers for every name.
func (d *dnsStage) trusted(ctx context.Context, parent string) bool {
	d.mu.Lock()
	c, ok := d.canaries[parent]
	if !ok {
		c = &canary{done: make(chan struct{})}
		d.canaries[parent] = c
	}
	d.mu.Unlock()

	if !ok {
		found, answered := d.query(context.WithoutCancel(ctx), randomLabel()+"."+parent)
		c.trusted = answered && !found
		close(c.done)
	}
	select {
	case <-c.done:
		return c.trusted
	case <-ctx.Done():
		return false
	}
}

func randomLabel() string {
	return fmt.Sprintf("tldx-%016x", rand.Uint64())
}

func (s *ResolverService) lookupForSale(ctx context.Context, domain string) (*forsale.Info, error) {
	if s.txtLookupFn == nil {
		return nil, nil
	}
	timeout := forSaleTimeout
	if s.app.Config.ContextTimeout > 0 {
		timeout = min(timeout, s.app.Config.ContextTimeout)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	info, ok, err := forsale.Lookup(ctx, domain, s.txtLookupFn)
	if err != nil && !isNotFound(err) {
		return nil, fmt.Errorf("for-sale lookup failed: %w", err)
	}
	if err != nil || !ok {
		return nil, nil
	}
	return &info, nil
}
