package resolver

import (
	"context"
	"testing"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClosedTLDs(t *testing.T) {
	mustNotAsk := WithRDAPQuerier(rdapError("must not be asked"))

	v, err := NewResolverService(config.NewTldxContext(), WithNSLookup(noDNS), mustNotAsk).CheckDomain(context.Background(), "x.google")
	require.NoError(t, err)
	assert.Equal(t, StatusReserved, v.Status)
	assert.Equal(t, SourceTLD, v.Source)
	assert.Equal(t, ".google is closed to the public", v.Details)

	v, err = NewResolverService(config.NewTldxContext(), WithNSLookup(onlyRegistered("about.google")), mustNotAsk).CheckDomain(context.Background(), "about.google")
	require.NoError(t, err)
	assert.Equal(t, StatusTaken, v.Status, "names the brand uses are still taken")
}

func TestEligibility(t *testing.T) {
	check := func(domain string, opts ...ResolverOption) Verdict {
		v, err := NewResolverService(config.NewTldxContext(), opts...).CheckDomain(context.Background(), domain)
		require.NoError(t, err)
		return v
	}
	v := check("x.bank", WithRDAPQuerier(rdapNotFound))
	assert.Equal(t, StatusAvailable, v.Status)
	assert.Equal(t, "banks", v.Eligibility)

	assert.Empty(t, check("x.bank", WithRDAPQuerier(rdapFound)).Eligibility, "only says who may have a free name")
	assert.Empty(t, check("x.com", WithRDAPQuerier(rdapNotFound)).Eligibility)
}

func TestNoLookupService(t *testing.T) {
	v, err := NewResolverService(config.NewTldxContext(), WithNSLookup(noDNS), WithRDAPQuerier(rdapNotFound)).CheckDomain(context.Background(), "x.gr")
	assert.Equal(t, StatusUnknown, v.Status)
	var noLookup *NoLookupError
	assert.ErrorAs(t, err, &noLookup)
	assert.EqualError(t, err, ".gr has no public lookup service")
}
